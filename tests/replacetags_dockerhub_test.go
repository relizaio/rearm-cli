package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/relizaio/rearm/cmd"
)

// A values line may spell out docker.io while the list names the image without it, and the other way
// round. The written reference has docker.io once.
func TestReplaceTagsDockerHubPrefix(t *testing.T) {
	oldRef := ":1.0@sha256:" + strings.Repeat("a", 64)
	newRef := ":2.0@sha256:" + strings.Repeat("b", 64)
	cases := []struct{ name, listed, line, want string }{
		{"listed short, line full", "team/ui", "uiImage: docker.io/team/ui", "uiImage: docker.io/team/ui"},
		{"listed full, line full", "docker.io/team/ui", "uiImage: docker.io/team/ui", "uiImage: docker.io/team/ui"},
		{"listed short, line short", "team/ui", "uiImage: team/ui", "uiImage: docker.io/team/ui"},
		{"listed full, line short", "docker.io/team/ui", "uiImage: team/ui", "uiImage: docker.io/team/ui"},
		{"double quotes", "team/ui", `uiImage: "docker.io/team/ui`, "uiImage: docker.io/team/ui"},
		{"single quotes", "team/ui", `uiImage: 'docker.io/team/ui`, "uiImage: docker.io/team/ui"},
		{"list item", "team/ui", "- docker.io/team/ui", "- docker.io/team/ui"},
		{"index host", "team/ui", "image: index.docker.io/team/ui", "image: docker.io/team/ui"},
		{"library image", "redis", "image: docker.io/library/redis", "image: docker.io/library/redis"},
		{"library image without library", "redis", "image: docker.io/redis", "image: docker.io/library/redis"},
		{"another registry is listed", "registry.example.com/team/ui", "image: registry.example.com/team/ui", "image: registry.example.com/team/ui"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			list := filepath.Join(dir, "list.txt")
			values := filepath.Join(dir, "values.yaml")
			line := c.line + oldRef
			for _, quote := range []string{`"`, "'"} {
				if strings.Contains(c.line, quote) {
					line += quote
				}
			}
			for path, text := range map[string]string{list: c.listed + newRef + "\n", values: line + "\nother: x\n"} {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var vars cmd.ReplaceTagsVars
			vars.TagSourceFile = list
			vars.TypeVal = "text"
			vars.Infile = values
			got := strings.TrimSpace(cmd.ReplaceTags(vars))
			if want := c.want + newRef + "\nother: x"; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}
