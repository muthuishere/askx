package askx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotifyOpen_AClickOpensThePage(t *testing.T) {
	for reply, opens := range map[string]bool{"default": true, "": false} {
		d := t.TempDir()
		put := func(name, body string) {
			if err := os.WriteFile(filepath.Join(d, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		put("notify-send", "echo \"$@\" > "+d+"/args; echo "+reply)
		put("xdg-open", "echo \"$1\" > "+d+"/opened")
		t.Setenv("PATH", d+":"+os.Getenv("PATH"))
		if err := notifyOpen("", "-t", "two\nlines", "http://localhost:1/chat/#a"); err != nil {
			t.Fatal(err)
		}
		var got []byte
		for range 40 {
			time.Sleep(50 * time.Millisecond)
			if got, _ = os.ReadFile(d + "/opened"); len(got) > 0 {
				break
			}
		}
		if (strings.TrimSpace(string(got)) == "http://localhost:1/chat/#a") != opens {
			t.Errorf("%q: opened %q", reply, got)
		}
		if a, _ := os.ReadFile(d + "/args"); !strings.HasSuffix(strings.TrimSpace(string(a)), "-- -t two lines") {
			t.Errorf("%q", a)
		}
	}
}
