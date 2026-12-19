package askx

import (
	"context"
	"fmt"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The optional risk guard (spec section 9). With guard: on, every tool call that the fixed rules
// have not denied is rated by the classifier of defaults.decision on ToolNexus's four-level
// rubric, and the rating can only raise the decision: allow to ask or deny, ask to deny.
//
// askx calls the guard itself, after its own rules, rather than putting it in front of them with
// ToolNexus's AsHook: AsHook runs the guard first, and an approved call then runs without going
// through the before-tool hook again, so a rule placed behind it would be skipped.
type guard struct {
	r  *run
	ds *decisionSource
	tk *tn.Toolkit
}

// guardVerdict is the guard's opinion of one call.
type guardVerdict struct {
	action string // allow | ask | deny
	reason string // "guard: medium risk": how the audit record words it
}

// newGuard builds the guard of an attempt, or returns nil when guard is off.
func (r *run) newGuard(ctx context.Context, tk *tn.Toolkit) (*guard, error) {
	if !r.cfg.guardOn() {
		return nil, nil
	}
	name := r.cfg.Defaults.Decision
	if name == "" {
		return nil, fmt.Errorf("guard: on needs defaults.decision, the profile that rates each tool call (askx config set defaults.decision NAME)")
	}
	ds, err := r.decisionSource(ctx, name, "", false)
	if err != nil {
		return nil, fmt.Errorf("guard: %v", err)
	}
	return &guard{r: r, ds: ds, tk: tk}, nil
}

// check rates one tool call. An error stops the run: a call that cannot be counted against the
// budget, or a budget that is spent. A classifier that fails is not an error here but a verdict:
// the guard is built to fail closed, so it denies.
func (g *guard) check(ctx context.Context, ev tn.BeforeToolEvent) (guardVerdict, error) {
	r := g.r
	if err := r.meter.room(true); err != nil {
		return guardVerdict{}, err
	}
	var used tokenCount
	cl, err := g.ds.build(used.add)
	if err != nil {
		return guardVerdict{action: actDeny, reason: "guard: classifier error: " + firstLine(err.Error(), 160)}, nil
	}
	tg, err := tn.NewToolGuard(cl, tn.ToolGuardOptions{OnError: tn.OnErrorClosed})
	if err != nil {
		return guardVerdict{}, err
	}
	call := tn.GuardedCall{Name: ev.Name, Arguments: guardArgs(ev.Args)}
	if t, ok := g.tk.Get(ev.Name); ok {
		call.Description = t.Description
	}
	v := tg.Check(ctx, call)

	if g.ds.reportsTokens {
		in, out, reported := used.get()
		sent := jsonSize(call.Arguments) + int64(len(call.Name)+len(call.Description))
		if err := r.meter.chargeDecision(decisionCharge{in: in, out: out, reported: reported, sent: sent}, g.ds.rates, g.ds.source); err != nil {
			return guardVerdict{}, err
		}
	} else if err := r.meter.room(false); err != nil { // a call of its own was charged: is there room still?
		return guardVerdict{}, err
	}

	out := guardVerdict{action: v.Action, reason: "guard: " + v.Reason}
	if v.Error != "" {
		out.reason += ": " + redactCommand(firstLine(v.Error, 160))
	}
	return out, nil
}

// guardArgs is what the classifier is told of a call's arguments: strings with obvious secrets
// redacted, and long ones cut, so a check sends neither a key nor a whole file.
func guardArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		if s, ok := v.(string); ok {
			s = redactCommand(s)
			if len(s) > guardArgBytes {
				s = s[:guardArgBytes] + "…"
			}
			out[k] = s
			continue
		}
		out[k] = v
	}
	return out
}

// guardArgBytes bounds each string argument sent to the classifier.
const guardArgBytes = 2000
