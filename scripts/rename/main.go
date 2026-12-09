// Command rename replaces the placeholder project name everywhere in one shot.
//
//	go run ./scripts/rename -name Ember -org ember-ai [-dry]
//
// Replaces: oldName->Name, oldName(lower)->name, oldName(upper)->NAME and oldOrg->org.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	oldName = "ThinAgent"
	oldOrg  = "thinagent-project"
)

var skipDirs = map[string]bool{"node_modules": true, ".git": true, "dist": true, "bin": true, ".task": true, "bindings": true, "archive": true}
var skipExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".ico": true, ".icns": true, ".jar": true, ".car": true, ".gif": true, ".exe": true, ".woff": true, ".woff2": true}

// skipFiles must be edited by hand: DECISIONS.md keeps historical decision text
// and settings.js keeps legacy saved-value matchers alongside a bindings import.
// Archived task docs are excluded by skipDirs ("archive").
var skipFiles = map[string]bool{
	"docs/DECISIONS.md":        true,
	"frontend/src/settings.js": true,
}

func main() {
	name := flag.String("name", "", "new product name, e.g. Ember (required)")
	org := flag.String("org", "", "new GitHub org (default: <name>-project)")
	dry := flag.Bool("dry", false, "preview only")
	flag.Parse()
	if *name == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *org == "" {
		*org = strings.ToLower(*name) + "-project"
	}
	// Org first: it contains the lowercase name.
	r := strings.NewReplacer(
		oldOrg, strings.ToLower(*org),
		oldName, *name,
		strings.ToLower(oldName), strings.ToLower(*name),
		strings.ToUpper(oldName), strings.ToUpper(*name),
	)
	self, _ := filepath.Abs("scripts/rename/main.go")

	var renames []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && p != "." {
				return filepath.SkipDir
			}
			if strings.Contains(d.Name(), oldName) {
				renames = append(renames, p)
			}
			return nil
		}
		if abs, _ := filepath.Abs(p); abs == self || skipExt[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		if skipFiles[filepath.ToSlash(p)] {
			return nil
		}
		if strings.Contains(d.Name(), oldName) {
			renames = append(renames, p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if n := r.Replace(string(b)); n != string(b) && !bytes.Contains(b, []byte{0}) {
			fmt.Println("content:", p)
			if !*dry {
				return os.WriteFile(p, []byte(n), 0o644)
			}
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Deepest paths first so parents stay valid.
	for i := len(renames) - 1; i >= 0; i-- {
		p := renames[i]
		np := filepath.Join(filepath.Dir(p), strings.ReplaceAll(filepath.Base(p), oldName, *name))
		fmt.Println("rename: ", p, "->", np)
		if !*dry {
			if err := os.Rename(p, np); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
	}
	fmt.Println("\nNow update oldName/oldOrg constants in this file if you plan to rename again.")
}
