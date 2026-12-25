package askx

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// What doctor, profile test, the library and --stream make of an image or video profile (spec
// sections 16.0, 16.10 and 16.13).

func TestS16_0_Doctor_AMediaProfileKeyIsLookedForUnderTheVariableOfItsProvider(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x}") // no key_env: fal's client reads FAL_API_KEY
	delete(m.vars, "FAL_API_KEY")
	out, o := m.cmd("doctor")
	if o.code != ExitConfig || out["healthy"] != false {
		t.Fatalf("%+v %v", o, out)
	}
	var found string
	for _, c := range out["checks"].([]any) {
		check := c.(map[string]any)
		if check["profile"] != "pic" {
			continue // clip names the key itself and is not the one under test
		}
		for _, p := range check["problems"].([]any) {
			found += p.(string) + "\n"
		}
		found += check["fix"].(string)
	}
	if !strings.Contains(found, "env var FAL_API_KEY") || !strings.Contains(found, "is not set") || !strings.Contains(found, "sec set FAL_API_KEY") {
		t.Fatalf("%q", found)
	}
	m.vars["FAL_API_KEY"] = mediaKey
	if out, o := m.cmd("doctor"); o.code != ExitOK || out["healthy"] != true {
		t.Fatalf("%+v %v", o, out)
	}
	if strings.Contains(o.stdout+o.stderr, mediaKey) {
		t.Fatal("doctor printed the key")
	}
	if len(m.mock.Calls()) != 0 {
		t.Fatal("doctor generated something")
	}
}

func TestS16_0_ProfileTest_AnImageOrVideoProfileMakesNoLiveCallBecauseAGenerationIsPaidFor(t *testing.T) {
	m := newMediaEnv(t)
	for name, ext := range map[string]string{"pic": "test.png", "clip": "test.mp4"} {
		out, o := m.cmd("profile", "test", name)
		if o.code != ExitOK || out["status"] != "ok" {
			t.Fatalf("%s: %+v %v", name, o, out)
		}
		live, _ := out["live"].(string)
		if !strings.HasPrefix(live, "skipped") || !strings.Contains(live, "pays for one generation") || !strings.Contains(live, ext) {
			t.Fatalf("%s: %q", name, live)
		}
	}
	if len(m.mock.Calls()) != 0 || len(m.configs()) != 0 {
		t.Fatal("a profile test paid for a generation")
	}
	// the checks that cost nothing still run
	delete(m.vars, "FAL_API_KEY")
	if out, o := m.cmd("profile", "test", "pic"); o.code == ExitOK || out["status"] == "ok" {
		t.Fatalf("a profile whose key is not set does not test ok: %+v %v", o, out)
	}
}

func TestS16_13_Media_TheLibraryMakesAnImageWithOutAndRefusesWhatAnImageCallCannotUse(t *testing.T) {
	m := newMediaEnv(t)
	c := approvalClient(t, m.env)
	res, err := c.Ask(context.Background(), "a red fox", WithProfile("pic"), WithOut("fox.png"))
	if err != nil || res.ExitCode != ExitOK || res.Type != DoesImage || res.Answer != "" || len(res.Files) != 1 || res.Files[0] != "fox.png" {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := m.readFile("fox.png"); got != string(testkit.TinyPNG) {
		t.Fatalf("%d bytes", len(got))
	}
	// the type is the extension of WithOut when no profile is named
	if res, err := c.Ask(context.Background(), "a fox runs", WithOut("run.mp4")); err != nil || res.Type != DoesVideo || res.Profile != "clip" {
		t.Fatalf("%+v, %v", res, err)
	}
	for name, opts := range map[string][]Option{
		"no WithOut":    {WithProfile("pic")},
		"the wrong one": {WithProfile("pic"), WithOut("fox.mp4")},
		"WithSession":   {WithProfile("pic"), WithOut("a.png"), WithSession("s")},
		"WithSchema":    {WithProfile("pic"), WithOut("a.png"), WithSchema(`{"type":"object"}`)},
		"WithSystem":    {WithProfile("pic"), WithOut("a.png"), WithSystem("be brief")},
		"WithAttach":    {WithProfile("pic"), WithOut("a.png"), WithAttach("ref.png")},
	} {
		res, err := c.Ask(context.Background(), "x", opts...)
		if !errors.Is(err, ErrUsage) || res == nil || res.ExitCode != ExitUsage {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
	if n := len(m.mock.Calls()); n != 2 {
		t.Fatalf("the refused calls made %d generations", n-2)
	}
}

func TestS16_13_Media_ALimitThatStopsAGenerationIsErrIncompleteAndTheFileIsStillThere(t *testing.T) {
	m := newMediaEnv(t)
	m.profile("pic", "{does: image, provider: fal, model: flux-x, key_env: FAL_API_KEY, cost: 5k}")
	res, err := approvalClient(t, m.env).Ask(context.Background(), "a red fox", WithProfile("pic"), WithOut("fox.png"), WithBudget(1000))
	if !errors.Is(err, ErrIncomplete) || res == nil || len(res.Files) != 1 {
		t.Fatalf("%+v, %v", res, err)
	}
	if m.readFile("fox.png") == "" {
		t.Fatal("the file is empty")
	}
}

func TestS3_Media_AStreamedTextCallShowsTheGenerationAsAToolCallAndItsResult(t *testing.T) {
	m := newMediaEnv(t)
	m.text(call("generate_image", drawFox), say("made it"))
	o := m.run("", "--stream", "--approve", "bypass", "draw a fox")
	if o.code != ExitOK {
		t.Fatalf("%+v", o)
	}
	var call, result map[string]any
	for _, ev := range events(t, o.stdout) {
		switch ev["type"] {
		case "tool_call":
			call = ev
		case "tool_result":
			result = ev
		}
	}
	if call == nil || call["name"] != "generate_image" || result == nil || result["name"] != "generate_image" || result["ok"] != true {
		t.Fatalf("%v %v", call, result)
	}
	if out, _ := result["output"].(string); !strings.HasPrefix(out, "image ready: ") {
		t.Fatalf("%q", out)
	}
}

func TestS3_Media_HelpAndSkillSayHowToMakeOneAndThatItIsPaidFor(t *testing.T) {
	help, ok := helpTopic("media")
	if !ok {
		t.Fatal("no media topic")
	}
	for _, want := range []string{"-o fox.png", "-o run.mp4", "defaults.image", "FAL_API_KEY", "exit 2", "generate_image", "approve deny", "$ASKX_HOME/media/RUN_ID/", "price unit"} {
		if strings.Contains(help, want) {
			continue
		}
		t.Errorf("help media does not say %q", want)
	}
	for _, want := range []string{`askx "a red fox, flat vector" -o fox.png`, "costs money", "exit 6", "--approve bypass"} {
		if !strings.Contains(skillText, want) {
			t.Errorf("the skill does not say %q", want)
		}
	}
	if !strings.Contains(skillText, "paid generation") {
		t.Error("the skill does not name paid generation among the permissions")
	}
}
