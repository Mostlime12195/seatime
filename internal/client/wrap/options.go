// Package wrap is how SeaTime sits between a terminal and an AI tool that
// runs in it (`seatime wrap`, started by the small launcher files package
// setup puts on PATH): it gives the tool a terminal of its own, passes
// every byte between the two terminals unchanged, and counts what is
// typed on the way (package keys). The counts go to a small file the
// daemon reads; nothing else is kept.
//
// It must never be why a tool does not start or does not work:
//   - Before the tool is started, anything that goes wrong ends in the
//     tool being run directly, as if SeaTime were not there (Run returns
//     an error and the caller calls Exec).
//   - Counting only looks at the bytes. If it fails, the bytes still flow.
//   - Nothing here waits for the daemon, the network or the database.
//
// Three processes take part: this one, which stays in the person's
// terminal; a second one that leads the tool's terminal the way a shell
// would, so that Ctrl-Z can stop the tool and `fg` can bring it back;
// and the tool.
package wrap

// Options say what to run.
type Options struct {
	Self string   // this binary
	Real string   // the tool's own binary
	Args []string // its arguments
	Dir  string   // where the counts file goes
}

// EnvMark is set for the tool: a launcher that finds it runs the tool
// directly (a tool inside a wrapped tool is not wrapped again; any value
// also switches wrapping off for one run).
const EnvMark = "SEATIME_WRAP"
