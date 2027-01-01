package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A redirect to another origin is not followed, and the command says which address answered and
// where it points. The requests are counted where they arrive.
func TestARedirectToAnotherOriginIsRefused(t *testing.T) {
	doc := artFile(t, t.TempDir(), "doc.json")
	cases := []struct {
		name string
		args []string
	}{
		{"a mutation", []string{"--branch", "main", "--component", "c"}},
		{"an upload", []string{"--branch", "main", "--component", "c",
			"--scearts", jsonArg(t, []any{art(doc, "OTHER", "d")})}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var atFirst, atSecond atomic.Int32
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atSecond.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{}}`))
			}))
			defer second.Close()
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atFirst.Add(1)
				w.Header().Set("Location", second.URL+r.URL.RequestURI())
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			defer first.Close()

			res := runImportChild(t, first.URL, "getversion", c.args, childOpts{})
			want := fmt.Sprintf("Error: rearm: %s redirects to %s, and this redirect is not followed; check the configured ReARM address\n",
				first.URL, second.URL)
			if res.exit != 1 || res.stderr != "" || res.stdout != want {
				t.Errorf("want exit 1 and %q, got\n%s", want, res)
			}
			if atFirst.Load() != 1 || atSecond.Load() != 0 {
				t.Errorf("want one request at the first server and none at the second, got %d and %d", atFirst.Load(), atSecond.Load())
			}
		})
	}
}
