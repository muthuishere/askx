package askx

import (
	"regexp"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// lookTools are the tools that only read, and only inside the folder: the working directory rule has
// been applied before.
var lookTools = map[string]bool{"read": true, "grep": true, "glob": true, "skill": true, "todowrite": true, "todoread": true}

// plainCommand is a command line with nothing in it that a shell acts on: one program and its words.
var plainCommand = regexp.MustCompile(`^[A-Za-z0-9 _./:=,%@+'"?-]+$`)

// lookCommands are the commands an agent with approve: every may run without asking. Each one shows
// something and changes nothing with any arguments that lookBan lets through. Anything else is asked
// about, so a command that is missing here costs a question, never a surprise.
var lookCommands = []string{
	"ps -axo rss=,comm=", "ps -axo pid=,rss=,comm=", "ps -axo pid=,pcpu=,rss=,comm=", "ps -eo pid=,rss=,comm=",
	"vm_stat", "df -h", "uptime", "sw_vers", "uname -a", "free -m", "date",
	"aos system info", "aos battery status", "aos network status", "aos process list", "aos process find", "aos disk list", "aos disk top",
	"aos window list", "aos app list", "aos service list", "aos service status", "aos doctor", "aos draw bubble",
	"klark agent list", "askx agent list", "askx agent show", "askx profile list", "askx version", "askx audit",
}

// lookOne looks at some processes by number: what they are and what they use, not their arguments,
// which can hold a secret.
var lookOne = regexp.MustCompile(`^ps -p [0-9]+(,[0-9]+)* -o pid=,rss=,comm=$`)

// exactLook says that a command is one of those those that take no further words: another
// flag could make them show more, such as the environment of a process.
func exactLook(c string) bool {
	return !strings.HasPrefix(c, "aos ") && !strings.HasPrefix(c, "klark ") && !strings.HasPrefix(c, "askx ")
}

// lookBan are flags that make a command above write a file.
var lookBan = regexp.MustCompile(`(^| )['"]*--(out|output|preview|csv|export|dir)\b`)

// onlyLooks says that a call changes nothing.
func onlyLooks(ev tn.BeforeToolEvent) bool {
	if lookTools[ev.Name] {
		return true
	}
	if ev.Name != "bash" {
		return false
	}
	cmd, _ := ev.Args["command"].(string)
	cmd = strings.TrimSpace(cmd)
	if !plainCommand.MatchString(cmd) || lookBan.MatchString(cmd) {
		return false
	}
	if lookOne.MatchString(cmd) {
		return true
	}
	for _, c := range lookCommands {
		if cmd == c || !exactLook(c) && strings.HasPrefix(cmd, c+" ") {
			return true
		}
	}
	return false
}
