package paths

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// LocationFile sits next to the executable and holds one line: the data root.
// The installer writes it when the user picks a folder other than the default.
// A relative path is relative to the executable's folder, so an install on a
// removable drive keeps working when the drive letter changes.
const LocationFile = "data-location.txt"

// locationRoot reads the data root chosen at install time from exeDir. The
// folder must already exist: a missing one usually means its drive is not
// connected, and starting with empty data would look like data loss.
func locationRoot(exeDir string) (string, bool, error) {
	file := filepath.Join(exeDir, LocationFile)
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	root := strings.TrimSpace(decodeText(raw))
	if root == "" {
		return "", false, nil
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join(exeDir, root)
	}
	root = filepath.Clean(root)
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return "", false, fmt.Errorf("the data folder was not found:\n%s\n\n"+
			"If it is on a USB or external drive, connect the drive and start the app again. "+
			"If the folder was moved, put its new path in:\n%s", root, file)
	}
	return root, true, nil
}

// decodeText accepts UTF-8 (hand edited) and UTF-16LE with a BOM (what the NSIS
// installer writes).
func decodeText(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		b = b[2:]
		units := make([]uint16, len(b)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return string(utf16.Decode(units))
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}
