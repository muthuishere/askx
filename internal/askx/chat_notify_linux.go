package askx

import (
	"context"
	"os/exec"
	"strings"
	"time"

	machine "github.com/muthuishere/aos/events"
)

func openPage(url string) error { return exec.Command("xdg-open", url).Run() }

// notifyWait is how long a click on a notification still counts.
const notifyWait = 30 * time.Minute

// notifyOpen posts a notification that opens url when it is clicked: notify-send (libnotify 0.8 or
// later) waits and prints the action. An older one, or none, posts a plain notification.
func notifyOpen(_, title, body, url string) error {
	title, body = noticeLine(title), noticeLine(body)
	if _, err := exec.LookPath("notify-send"); err != nil {
		return machine.Notify(title, body, true)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), notifyWait)
		defer cancel()
		out, err := exec.CommandContext(ctx, "notify-send", "--app-name=Askx", "--action=default=Open", "--wait", "--", title, body).Output()
		switch {
		case ctx.Err() != nil:
		case err != nil:
			machine.Notify(title, body, true)
		case strings.TrimSpace(string(out)) == "default":
			openPage(url)
		}
	}()
	return nil
}
