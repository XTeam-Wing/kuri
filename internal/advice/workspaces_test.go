package advice

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceConfig(t *testing.T) {
	home := testHome(t)
	want := []string{"Developer", "Projects", "Code"}
	if !slices.Equal(workspaces(home), want) {
		t.Fatal("unexpected default paths")
	}
	file(t, filepath.Join(home, "Team", "src", "a"), "test")
	if err := os.Symlink(t.TempDir(), filepath.Join(home, "linked")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library/Application Support/Kuri/workspaces.json")
	file(t, path, `["Team/src","Team/src","Team","/","../outside",".",".codex","linked","Projects","Team//src","Team/src/../"]`)
	if got := workspaces(home); !slices.Equal(got, append(want, "Team/src")) {
		t.Fatalf("unexpected workspace roots %v", got)
	}
	file(t, path, `["Team/src"] invalid`)
	if !slices.Equal(workspaces(home), want) {
		t.Fatal("accepted invalid JSON")
	}
}
