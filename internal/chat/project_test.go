package chat

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUpdateProjectFolders(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, EchoResponder{})
	a, b := t.TempDir(), t.TempDir()
	p, err := svc.CreateProject("", a)
	if err != nil {
		t.Fatal(err)
	}

	// The first folder is the main one; duplicates (by case) are dropped.
	if _, err := svc.UpdateProject(p.ID, "Two", []string{b, a, strings.ToUpper(b)}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetProject(p.ID)
	if got.Name != "Two" || got.RootPath != b || !reflect.DeepEqual(got.Folders, []string{a}) {
		t.Fatalf("project = %+v", got)
	}

	for name, folders := range map[string][]string{
		"no folders":    nil,
		"relative path": {b, "some/where"},
		"missing":       {b, filepath.Join(b, "nope")},
	} {
		if _, err := svc.UpdateProject(p.ID, "Two", folders); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := svc.UpdateProject(p.ID, " ", []string{b}); err == nil {
		t.Error("empty name: want an error")
	}
	if again, _ := st.GetProject(p.ID); !reflect.DeepEqual(again, got) {
		t.Fatalf("a rejected update changed the project: %+v", again)
	}
}
