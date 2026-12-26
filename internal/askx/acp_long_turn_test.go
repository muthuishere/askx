package askx

import (
	"fmt"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// ToolNexus times the whole turn with its permission timeout, 30 seconds unless it is given one, so a
// longer turn was cut off as "hung waiting on session/request_permission" though nothing had asked.
func TestACP_ALongTurnIsNotAHungPermission(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 31 seconds")
	}
	t.Parallel()
	for name, timeout := range map[string]string{"the profile's timeout": "timeout: 2m, ", "no timeout": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.profile("agent", fmt.Sprintf("{does: text, provider: acp, tools: none, %s%s}", timeout,
				procFlow(testkit.ACPScript{Turns: []testkit.ACPReply{{DelayMS: 31000, Chunks: []string{"late"}}}}.Proc(t))))
			if r, o := e.ask("", "hi"); o.code != 0 || r.Answer != "late" {
				t.Fatalf("%+v %+v", r, o)
			}
		})
	}
}
