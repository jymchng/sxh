// Package fake provides the deterministic fake provider used by tests and
// offline development. Behaviour is fully scripted: steps are consumed in
// order, one per CreateResponse call, producing text deltas, tool calls,
// usage numbers and injected errors. No randomness, no network, no keys.
//
// # Script
//
// A script is a list of [Step] values given to [New] (or replaced later
// with [Fake.SetSteps], which also rewinds the cursor). Each
// CreateResponse call consumes the next step; when the script is
// exhausted the call fails with an error. The step kinds are:
//
//   - [TextStep]: streams each chunk as an EventDelta and completes with
//     one assistant text message (the chunks concatenated) plus the
//     step's Usage;
//   - [ToolCallStep]: streams Thinking (if any) as a text delta, then
//     completes with a message holding one tool_use block (CallID, Tool,
//     Args) followed by FinalText if set. The thinking delta is not part
//     of the final message;
//   - [ErrorStep]: CreateResponse succeeds and the stream's first Next
//     yields EventError with the given error, which lets tests exercise
//     the classification and retry path (use
//     [github.com/sxh-io/sxh/internal/providers.Error] values for
//     retryable or non-retryable failures);
//   - [StreamInterruptStep]: streams its Deltas then fails mid-stream with
//     the given error.
//
// # Observation
//
// The fake records every request it receives ([Fake.Requests] returns a
// copy), so tests can assert on how the agent loop assembled its context
// ([Fake.Remaining] reports unconsumed steps). Even a request that finds
// the script exhausted is recorded.
//
// # Usage
//
//	f := fake.New("", // default model name "sxh-fake-1"
//		fake.ToolCallStep{CallID: "c1", Tool: "read_file",
//			Args: json.RawMessage(`{"path":"README.md"}`)},
//		fake.TextStep{Chunks: []string{"done", "."}},
//	)
//	reg := providers.NewRegistry("fake")
//	reg.Register(f)
//
// # Concurrency and caveats
//
// All [Fake] methods are safe for concurrent use (one mutex guards the
// script cursor and the request log). Each returned stream is also
// mutex-protected and produces its events lazily on the first Next call;
// it does not consult the context. [Fake.Name] is always "fake", so the
// adapter is registered under that name whatever it is called in the
// daemon configuration.
//
// # Declarative scripts
//
// Besides the FIFO queue (which always wins while non-empty), the fake
// accepts declarative scripts ([Fake.SetScript], [Fake.SetScriptPath],
// [ParseScript]): rules matched against the request (turn input, system
// prompt, model) with a stateless step index derived from the request
// itself, so parallel sessions, subagents and compaction calls select their
// own steps deterministically. Daemons load scripts from JSON via the
// config script_path or the SXH_FAKE_SCRIPT environment variable and
// reload them when the file changes. Without any script the fake echoes
// the turn input.
//
// Streams are produced lazily: delays and gates honour ctx, so tests can
// freeze a stream mid-flight (Hold/WaitHeld/Release) and cancellation
// reaches the provider.
package fake
