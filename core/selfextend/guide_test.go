package selfextend

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The guide names every part of the interface a plugin can override.
func TestGuideListsEveryPart(t *testing.T) {
	files, _ := filepath.Glob("../../frontend/src/*.js")
	named := regexp.MustCompile(`\b(?:view|action|region)\(\s*"([\w.]+)"`)
	region := regexp.MustCompile(`(?m)^\s*\["([\w.]+)", "[^"]+", (?:app|document)\.`)
	guide := guideFor("change-core")
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range append(named.FindAllStringSubmatch(string(b), -1), region.FindAllStringSubmatch(string(b), -1)...) {
			n++
			if !strings.Contains(guide, "\n- "+m[1]+": ") {
				t.Errorf("%s: the guide does not list the part %q", filepath.Base(f), m[1])
			}
		}
	}
	if n < 45 {
		t.Fatalf("found only %d parts in the frontend", n)
	}
}
