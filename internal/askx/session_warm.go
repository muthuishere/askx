package askx

import "strconv"

// warmName salts the warm-daemon session key with the askx session ID and its edit revision.
// A warm ACP/CLI backend keeps its own conversation state; after a rewind, drop or restore the
// revision changes, so the edited session gets a fresh backend session and can never see the
// removed turns. Calls without --session keep the plain profile name (unchanged behaviour).
func warmName(h, profile, session string) string {
	if session == "" {
		return profile
	}
	return profile + "#" + session + "@" + strconv.Itoa(SessionRevision(h, session))
}
