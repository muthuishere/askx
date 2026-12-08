package askx

import "testing"

func TestHarnessSkippedWhenToolsOff(t *testing.T) {
	for _, c := range []string{"freehand", "codemode"} {
		if h, err := harnessFor(Profile{CoreTools: c}, nil, false); h != nil || err != nil {
			t.Errorf("%s with tools off must yield no harness: %v %v", c, h, err)
		}
	}
}
