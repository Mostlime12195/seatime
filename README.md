# SeaTime

SeaTime counts the hours that you spend building software with AI tools. It is experimental.

It counts the time that you type prompts, read what the agent did, and edit code by hand. Agent time counts only while you are there. A repeated prompt counts for less. The full rule is in [docs/RULE.md](docs/RULE.md).

SeaTime runs on your computer and sends your hours to a SeaTime server. You see them on the server's website.

## Supported tools

- **AI coding tools.** Tested: Claude Code, Cursor, Gemini CLI. Not tested yet: Codex CLI, opencode, GitHub Copilot, Windsurf, Antigravity, Kilo Code, Aider, Cline, Roo Code, Amp. See [docs/ADAPTERS.md](docs/ADAPTERS.md).
- **Editors.** SeaTime uses your WakaTime or Hackatime plugin.
- **Other tools.** See [PLUGINS.md](PLUGINS.md).

The AI model and the tool do not change your hours.

## Install

Copy the install command from the home page of your SeaTime server and run it in a terminal:

```sh
# macOS / Linux
curl -fsSL https://seatime.example.com/install.sh | sh
```

```powershell
# Windows (PowerShell 5.1 or newer)
irm https://seatime.example.com/install.ps1 | iex
```

You do not need admin rights. The installer:

1. Checks the checksum of the download.
2. Adds SeaTime's hooks to each AI tool that it finds.
3. Adds one line to your shell's startup file, so that SeaTime can count how much you type into Claude Code and Codex.
4. Starts SeaTime in the background.
5. Connects your WakaTime or Hackatime plugin.
6. Opens your browser so that you can sign in.

## Use

Work as usual. Your hours show on your profile in a few minutes.

SeaTime shows an icon in the menu bar or system tray. It finds new AI tools by itself, and it repairs its hooks if a tool update removes them.

You control everything else on the Settings page of the website: your computers, project names, updates, the prompt check, and how to remove SeaTime or delete your account.

## Privacy

Most of what SeaTime sends is a time, a count, or a keyed hash that nobody can read back. It also sends a few names: your computer's name, the AI tools and models that you use, your commit ids, and the URL of a public repo.

From the work itself, a person can read only three things:

- **Project names.** For a project that is not a public repo, this is the name of its folder, never the path.
- **The paths of files that you edit by hand**, inside the project's git repo. Your editor plugin already sends these to Hackatime.
- **Your prompts, only while the prompt check is on.** Each new prompt goes to the server with the chat and code change around it, the project's name, some of its file names and the start of its README. An AI model reads them. The server stores none of them. You can turn the check off on the Settings page. Prompts from that time are checked later, if an application that you connected reads the project.

SeaTime never sends shell commands, folder paths, or which keys you press. [pkg/api/WIRE.md](pkg/api/WIRE.md) lists every field that is sent.

SeaTime keeps the text of your prompts on your computer. You can delete it on the Settings page, but a prompt without its text cannot be checked.

SeaTime passes your editor time to Hackatime unchanged. You can turn this off. Data from AI tools never goes to Hackatime.

## Applications

An application, such as the site of a Hack Club YSWS program, reads your hours from SeaTime the same way that it reads them from Hackatime. SeaTime first shows you what the application will see, and asks you to allow it.

Every hour, the server checks your records and counts the hours itself. Applications read these hours with a status: verified, pending or failed. See [YSWS.md](YSWS.md).

## Development

- **Server.** `seatimed` is one Go binary. It uses Postgres, or a SQLite file. See [docs/SERVER.md](docs/SERVER.md).
- **Build.** You need Go 1.27 or newer.

  ```sh
  go build -o bin/seatime ./cmd/seatime     # client
  go build -o bin/seatimed ./cmd/seatimed   # server
  go test ./...
  ```

- **New AI tools.** See "Writing a new adapter" in [docs/ADAPTERS.md](docs/ADAPTERS.md).
- **Command line.** You never need it. `seatime help` lists the commands.

## License

AGPLv3. See [LICENSE](LICENSE).
