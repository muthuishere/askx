// Package testkit is the shared test kit for askx: a scripted stand-in for
// every outside thing askx talks to, so that no test needs a network, a key or
// an installed CLI (docs/SPEC-NEXT.md, section 13).
//
//	Mock LLM         llm.go         OpenAI and Anthropic wire formats, JSON and SSE
//	Mock ACP         acp.go         a child process speaking ACP JSON-RPC over stdio
//	Mock CLI         cli.go         a child process that prints a scripted answer
//	Mock classifier  classifier.go  ToolNexus's static recorded-answers mode
//	Mock media       media.go       a ToolNexus custom media client
//	Mock price hook  pricehook.go   a script with fixed rates that counts its calls
//
// Child processes are the test binary itself, re-executed. A package that
// starts one needs a TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(testkit.Main(m)) }
//
// Main runs the helper role named by the environment when the binary was
// started as one, and the tests otherwise. No go build, no installed tool and
// no path lookup is involved, so it works the same on every OS.
//
// The kit imports ToolNexus and the standard library only. It must never
// import internal/askx: the tests of that package import the kit.
package testkit
