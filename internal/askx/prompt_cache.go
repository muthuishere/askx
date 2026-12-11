package askx

import tn "github.com/muthuishere/toolnexus/golang"

// promptCache is always on for API calls (context first). Anthropic gets cache_control
// breakpoints on the tools, the system prompt and the latest message (5-minute cache,
// matching the 5-minute folder session); OpenAI-compatible servers cache the prefix
// themselves and get prompt_cache_key = the session.
func promptCache(session string) *tn.PromptCacheOptions {
	return &tn.PromptCacheOptions{Key: session}
}
