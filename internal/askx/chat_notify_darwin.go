package askx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	machine "github.com/muthuishere/aos/events"
)

// macOS gives the click on a notification to the app that posted it. One posted with osascript belongs
// to Script Editor, which answers with its open dialog. So askx makes a small app of its own, in its
// home, with the tools every Mac has: started with a message waiting, the app posts it; started
// without one, which is what a click does, it opens the page the last message was about.

const notifierScript = `property base : %s
on openPage()
	try
		set u to do shell script "cat " & quoted form of (base & "url")
		if u starts with "http://" then do shell script "open " & quoted form of u
	end try
end openPage
on run
	try
		set f to quoted form of (base & "next")
		set p to paragraphs of (do shell script "cat " & f & " && rm " & f)
	on error
		openPage()
		return
	end try
	display notification (item 2 of p) with title (item 1 of p) sound name "default"
	delay 1
end run
on reopen
	openPage()
end reopen
`

// notifierVersion changes when the app has to be made again.
const notifierVersion = "1"

var notifyMu sync.Mutex

// notifyOpen posts a notification that opens url when it is clicked.
func notifyOpen(home, title, body, url string) error {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	title, body = noticeLine(title), noticeLine(body)
	dir := filepath.Join(home, "notify")
	app, err := notifierApp(dir)
	if err == nil {
		err = postWith(app, dir, title, body, url)
	}
	if err != nil { // better one that cannot be clicked than none
		return errors.Join(err, machine.Notify(title, body, true))
	}
	return nil
}

func postWith(app, dir, title, body, url string) error {
	next := filepath.Join(dir, "next")
	if err := writeAtomic(filepath.Join(dir, "url"), []byte(url), 0o600); err != nil {
		return err
	}
	if err := writeAtomic(next, []byte(title+"\n"+body+"\n"), 0o600); err != nil {
		return err
	}
	if _, err := tool("open", "-g", app); err != nil {
		os.Remove(next)
		return err
	}
	for range 50 {
		if _, err := os.Stat(next); err != nil {
			return nil // the app has taken it
		}
		time.Sleep(200 * time.Millisecond)
	}
	os.Remove(next)
	return errors.New("the notifier did not start")
}

func openPage(url string) error {
	_, err := tool("open", url)
	return err
}

// notifierApp makes the app unless it is there.
func notifierApp(dir string) (string, error) {
	app, stamp := filepath.Join(dir, "Askx.app"), filepath.Join(dir, "version")
	want := notifierVersion + " " + dir
	if b, err := os.ReadFile(stamp); err == nil && string(b) == want {
		if _, err := os.Stat(app); err == nil {
			return app, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, "make-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	src, made := filepath.Join(tmp, "a.applescript"), filepath.Join(tmp, "Askx.app")
	quoted := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(dir+"/") + `"`
	if err := os.WriteFile(src, []byte(fmt.Sprintf(notifierScript, quoted)), 0o600); err != nil {
		return "", err
	}
	if _, err := tool("osacompile", "-o", made, src); err != nil {
		return "", err
	}
	plist := filepath.Join(made, "Contents", "Info.plist")
	for _, kv := range [][3]string{{"CFBundleIdentifier", "-string", "io.github.muthuishere.askx.notifier"}, {"CFBundleName", "-string", "Askx"}, {"LSUIElement", "-bool", "true"}, {"CFBundleIconFile", "-string", "askx"}} {
		if _, err := tool("plutil", "-replace", kv[0], kv[1], kv[2], plist); err != nil {
			return "", err
		}
	}
	tool("plutil", "-remove", "CFBundleIconName", plist) // there only on newer systems; it would hide the icon below
	if icon, err := chatWeb.ReadFile("chatweb/icon-512.png"); err == nil {
		png := filepath.Join(tmp, "icon.png")
		if os.WriteFile(png, icon, 0o600) == nil {
			tool("sips", "-s", "format", "icns", png, "--out", filepath.Join(made, "Contents", "Resources", "askx.icns")) // without it the app has a plain icon
		}
	}
	if _, err := tool("codesign", "--force", "--deep", "-s", "-", made); err != nil {
		return "", err
	}
	if err := os.RemoveAll(app); err != nil {
		return "", err
	}
	if err := os.Rename(made, app); err != nil {
		return "", err
	}
	return app, writeAtomic(stamp, []byte(want), 0o600)
}

// tool runs a program of the system.
func tool(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %v: %s", name, err, strconv.Quote(firstLine(string(b), 200)))
	}
	return string(b), nil
}
