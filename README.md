# SeaTime

SeaTime is an experimental tracker. It counts the hours that you spend building software with AI tools: typing prompts, reading what the agent did, steering it, and editing code by hand. The time that an agent works counts only while you are there. Asking for the same fix again and again counts for less. The whole rule fits on one page: [docs/RULE.md](docs/RULE.md).

SeaTime runs on your computer and sends your hours to a SeaTime server. You see them on that server's website.

## What it works with

- **AI tools for coding**, through their hooks or their logs. Time goes to the repository that the tool runs in. Claude Code, Cursor and Gemini CLI have been tested with real installs. Support for the other tools was written from their documentation and has not been tested live yet: Codex CLI, opencode, GitHub Copilot, Windsurf, Antigravity, Kilo Code, Aider, Cline, Roo Code and Amp. The status of each tool is in [docs/ADAPTERS.md](docs/ADAPTERS.md).
- **Editors**, through the WakaTime or Hackatime plugin that you already use.
- **Anything else**, through a local HTTP endpoint. See [PLUGINS.md](PLUGINS.md).

The AI model and the tool that you use never change your hours, so free tools count the same as paid ones.

## Install

Copy the line for your system from your SeaTime server's home page and paste it into a terminal. It looks like this:

```sh
# macOS / Linux
curl -fsSL https://seatime.example.com/install.sh | sh
```

```powershell
# Windows (PowerShell 5.1 or newer)
irm https://seatime.example.com/install.ps1 | iex
```

You do not need admin rights. The installer checks the SHA-256 checksum of the download. Then it:

- adds SeaTime's hooks to every AI tool that it finds;
- puts a launcher in front of Claude Code and Codex in the terminal (one line in your shell's startup file), so that SeaTime can count how much you type into them. If SeaTime is missing or broken, the tool starts as it always did;
- starts SeaTime in the background, and again each time the computer starts;
- connects your WakaTime or Hackatime editor plugin, as described under Privacy;
- opens your browser so that you can sign in.

That is the last step you take in a terminal. Everything after it happens on its own or on the website.

## Using it

Code as usual. Your hours show on your profile on the website within a few minutes.

SeaTime puts an icon in the menu bar on macOS, in the notification area on Windows and in the system tray on Linux. Its menu shows your time today, the time that is not checked yet, and the project that you are working on. From the menu you can open the website, send your records now and check for updates. You can also hide the icon until the next login. On Linux, the desktop has to show status icons; GNOME needs the AppIndicator extension for that.

SeaTime looks for new AI tools every 10 minutes and adds its hooks to them. If an update of a tool removes the hooks, SeaTime puts them back. If you used a tool while its hooks did not work, SeaTime fills in that time from the tool's own log.

The Settings page on the website lists your computers. For each one, it shows when it last synced, its SeaTime version, the AI tools that it found, and any problem. If a computer is signed out, SeaTime opens the sign-in page in your browser. The Settings page also shows a button to approve that computer.

A project that is not a public repo shows under the name of its folder until you give it another name. You can rename or hide it on the Settings page.

## Settings

These are on the Settings page. Each computer applies them within a minute or two.

- **Also send editor time to Hackatime.** On at first. See Privacy.
- **Update SeaTime automatically.** On at first. SeaTime installs only releases that are signed with the SeaTime release key. If a new version does not work on your computer, SeaTime goes back to the previous version.
- **Check my prompts with AI.** On at first. See Privacy.
- **Delete prompt text on all my computers.** See Privacy.
- **Remove SeaTime from this computer.** This takes SeaTime's hooks out of your AI tools, gives your editor plugin its old settings back, and stops SeaTime on that computer. You can also delete SeaTime's data there.
- **Delete my SeaTime account.** This deletes your projects, hours, computers and prompt checks from SeaTime, and the applications that you made or allowed. Your computers then remove SeaTime by themselves. Your Hack Club account stays as it is.

## Privacy

Three things leave your computer in a form that a person can read:

- **The names of your projects.** A project is a folder, and it stays the same project when you add a git remote to it or the repo moves. A project that is not a public repo goes by the name of its folder: SeaTime sends that name, never the path to the folder. You can rename or hide a project on the Settings page.
- **The files that you edit by hand inside a project's git repo.** They are sent with their path inside the repo, the same way that your editor plugin already sends them to Hackatime.
- **Your prompts, while the prompt check is on.** They are sent so that an AI model can read them, and they are not stored. The paragraph after this list says what goes with them.

Nothing else does. Shell commands, the paths to your folders and files outside the repo are never sent as they are. A sync sends your totals for each minute and a hash of the log on your computer. Each computer also sends records so that the server can check your hours. In those records, prompts, commands, folders and paths are keyed hashes that nobody can read back; only the edited files above go with their path. [pkg/api/WIRE.md](pkg/api/WIRE.md) lists every field that is sent.

SeaTime keeps the text of your prompts on your computer. While the prompt check ([docs/RULE.md](docs/RULE.md)) is on, your computer sends each new prompt to the server, with the chat and the code change around it, and with the project's name, some of its file names and the start of its README. The server passes these to an AI model for the check and stores none of them. The Settings page shows whether the check is on, and you can turn it off for yourself there. Prompts that you send while it is off stay on your computer until an application that you connected reads the project. Then they are sent for the check. You can delete the prompt text from the Settings page. The hashes stay, so your hours and the records that the server checks do not change. A prompt that you send again also still counts as a repeat. A prompt without its text cannot be checked. So if a prompt is still waiting for the check, or if the server asks for it later, its time does not count.

SeaTime also notes how much you type into an AI tool: how many keys, deletes and pasted characters in a terminal, and on macOS, if you allow it, how long the text in an AI app's message box is. It records these numbers and never which keys you pressed or what you wrote. They show a reviewer that a prompt was typed. They do not change your hours. macOS asks for the Accessibility permission before SeaTime may look at an app; the menu bar icon offers it, and SeaTime works the same if you say no.

If your editor has the WakaTime or Hackatime plugin, SeaTime reads its heartbeats and passes them on to Hackatime unchanged, so your Hackatime stats stay the same. You can turn that off on the Settings page. Data from AI tools is never sent to Hackatime.

## Applications

Applications, such as the site of a Hack Club YSWS program, read your hours from SeaTime the way that they read them from Hackatime. The first time that an application connects, SeaTime shows you what it would see (your project names, hours and commit list). Then it asks you whether to allow it. You can take that permission back in Settings. You do not need to submit anything.

Each computer sends its records as you work. Every hour, on the hour, the server checks the new records against the hashes that your computer sent while you worked, and it counts the hours itself. It does this whether or not your computer is still on. Applications read those checked hours, with a status: verified, pending (not checked yet) or failed (some records did not match). [YSWS.md](YSWS.md) is for people who build applications.

## Running a server

`seatimed` is one Go binary. It keeps its data in Postgres, or in a SQLite file when you run it on your own computer. [docs/SERVER.md](docs/SERVER.md) covers setup, deployment and releases.

## Contributing

You need Go 1.27 or newer. Only the macOS menu bar icon uses cgo. A macOS binary that is built without cgo works, but it has no icon.

```sh
go build -o bin/seatime ./cmd/seatime     # client
go build -o bin/seatimed ./cmd/seatimed   # server
go test ./...
```

To add support for another AI tool, read "Writing a new adapter" in [docs/ADAPTERS.md](docs/ADAPTERS.md). The counting rule is in `pkg/ledger`. A test checks that the numbers in docs/RULE.md match it.

## Command line (optional)

You never need these. Most of them do the same thing as the website, or as something that SeaTime does on its own. The rest are for people who want to look closer.

- `seatime today`, `seatime dash`: your hours, in the terminal or on a page served by your own computer.
- `seatime status`, `seatime doctor`: what SeaTime is doing, and a check that also repairs hooks. `seatime doctor --apps` shows what SeaTime can read of AI apps' message boxes on this computer.
- `seatime login`: sign this computer in again.
- `seatime name <project> <name>`: name a project. A name set on the website takes priority.
- `seatime setup --also-hackatime=false`, `seatime update off`, `seatime forget`, `seatime uninstall`: the same as the settings above. `seatime update` installs the newest release now. `seatime uninstall --harness claude-code` removes the hooks from one tool, and SeaTime does not add them back.
- `seatime setup --yes --no-wakatime`, `--no-service`, `--no-login`: install without those steps.
- `seatime tray off`, `seatime tray on`: remove the menu bar icon from this computer, or bring it back. `seatime setup --yes --no-tray` installs without it.
- `seatime inspect`: print exactly what the next sync would send (`--segment <project>`: a project's records as they are sent for checking).
- `seatime emit`, `seatime token`: for plugins ([PLUGINS.md](PLUGINS.md)).

A build that you compile from source never updates itself.

## License

AGPLv3. See [LICENSE](LICENSE).
