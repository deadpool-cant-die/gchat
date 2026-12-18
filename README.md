# gchat

**Under active development.** A Google Chat CLI and MCP server for macOS and Linux. Run it locally or host it for claude.ai. Read a conversation, prepare a draft and review its destination before sending. The MCP server sends only after you approve the message.

[한국어](README.ko.md) · [Agent instructions](skills/gchat/SKILL.md) · [MIT license](LICENSE)

## Install

From a checkout with Go 1.26 or later, run `go install ./cmd/...`. Add `$(go env GOPATH)/bin` to PATH if GOBIN is unset. Check both command paths with `command -v gchat gchat-mcp`. Use a separate GOBIN if either name is already in use.

After the v0.1.0 release, Homebrew can use this repository directly. The formula builds from the version tag.

```sh
brew tap justn-hyeok/gchat https://github.com/justn-hyeok/gchat.git
brew install justn-hyeok/gchat/gchat
```

Or download the matching archive and checksums.txt from [Releases](https://github.com/justn-hyeok/gchat/releases). Pick darwin or linux and amd64 or arm64. Compare `shasum -a 256 gchat_v0.1.0_linux_amd64.tar.gz` for your file with the matching line. Extract into an empty directory and put both executables on PATH. The generated gchat.rb contains the binary URLs and digests for Homebrew versions that accept local formulas.

## Connect Google Chat

1. Use a Google Workspace account with Chat enabled. In a [Google Cloud project](https://console.cloud.google.com/), enable the [Google Chat API](https://console.cloud.google.com/apis/library/chat.googleapis.com). Complete the Chat API Configuration page if required. See [Google's user authorization guide](https://developers.google.com/workspace/chat/authenticate-authorize-chat-user).
2. In Google Auth Platform, set Branding and Audience. Add yourself as a test user for an external app in testing. Under Data Access allow openid, email and the Google Chat scopes listed below. A Workspace administrator may need to allow the app.
3. Create an OAuth client of type **Desktop app**. Download the JSON privately. Run these commands in your own terminal, replacing the sample filename.

```sh
gchat setup --client ./desktop-client.json
gchat config
gchat auth
gchat spaces
```

Choose the intended account in the browser. Authorization uses PKCE and a temporary loopback callback on the same computer. The link expires after 300 seconds. Only the CLI starts login. Testing grants can expire, so repeat `gchat auth` if necessary.

Requested Chat scopes use the prefix `https://www.googleapis.com/auth/chat.` followed by `messages`, `spaces`, `memberships.readonly` and `customemojis.readonly`. The first two allow changes to messages and spaces. Anyone with the OAuth files can bypass CLI safeguards. Protect the profile and the original download.

## Review a message

Replace spaces/ID with a result from spaces. Use a private test room for the first run.

```sh
gchat target add room spaces/ID
gchat read room --since 2h --limit 10 --json
id=$(gchat draft room --text "Meeting moved to Friday")
gchat show "$id"
gchat send "$id"
```

The last command previews the message. To deliver, run `gchat send "$id" --go` yourself and verify the full target, text and attachment paths in the desktop dialog. macOS uses AppleScript. Linux requires a graphical session with Zenity at /usr/bin/zenity. Cancellation, a missing dialog or an oversized confirmation blocks the action. A command-line phrase cannot approve it. Never give an agent desktop control over this dialog.

| Task | Commands |
| --- | --- |
| Manage aliases | `target list`, `target remove room`, `target find-dm EMAIL`, `target add-auto spaces/ID` |
| Inspect | `spaces --json`, `read room --before DATE`, `new room --from EMAIL` for DM counts since the previous check |
| Draft | `drafts`, `draft room --file body.txt --attach report.pdf`, `draft room --attach-only --attach chart.png`, `--no-footer` |
| Review changes | `edit MESSAGE_ID --text TEXT`, `delete MESSAGE_ID`, `make-test-space` preview by default. Add `--go` for interactive confirmation. |
| Media | `attach-save MESSAGE_ID --i 0`, `attach-open MESSAGE_ID`, `emoji-open ID`, `emoji-dict --days 7` |
| Masking | `reveal MESSAGE_ID --hit 0` requires confirmation. `--remember` requires another confirmation. Manage CLI exceptions with `allow list`, `allow remove ID`, `allow clear`. |

Drafts bind the space and attachment digests. They expire for delivery after 48 hours. If a send has an uncertain outcome, inspect the conversation before creating another draft. Edits and deletions save a local backup.

## MCP and Codex

Run `codex mcp add gchat -- gchat-mcp` after CLI setup. Other clients can launch `gchat-mcp` over stdio without arguments. Use the same profile as the CLI. The tools are `spaces`, `read` with target and optional limit, since or before, `draft` with target and text, `preview` with id, `send` with the fields that preview returns, and `cli` with args. The server returns structured results. No tool can approve an action for you.

`cli` runs any gchat command, for example `{"args": ["target", "list"]}`. Sending, editing and deleting ask for approval as described below. Creating a test space and revealing masked values always open the desktop dialog. `target add`, `target remove`, `pause clear` and `attach-save --dir` also ask first. Other commands run without approval, including `allow remove`, `watch on`, attachment downloads and `auth`, which opens a browser. Masking exceptions you saved with `--remember` apply to `cli` reads but not to the `read` tool. `events` needs `--once` here.

`send` takes id, hash, room, space, target and text from `preview` and waits for your approval. Where the question appears depends on the client.

| Client | Where you approve |
| --- | --- |
| Claude Code 2.1.352 or later | The tool permission prompt, even when permission prompts are bypassed. With Remote Control it can reach your phone. Attachments, edits and deletions use a question form instead. |
| Codex that allows MCP questions | A question in the conversation. Choose Send. |
| Codex with `approval_policy = "never"`, and clients without MCP elicitation | The desktop dialog on the computer running gchat-mcp. |

To answer inside Codex without other approval prompts, use these settings. The policy applies to every MCP server, so other servers may start asking for approval. Their own `default_tools_approval_mode` controls that.

```toml
approval_policy = { granular = { sandbox_approval = false, rules = false, mcp_elicitations = true } }

[mcp_servers.gchat]
command = "gchat-mcp"
default_tools_approval_mode = "approve"
tool_timeout_sec = 330
```

The question shows the alias, the room name from Google and the space ID. Check the room name, because an alias can point to any room. An answer counts once and only for the exact text shown. A chat reply is not an approval. Anything that can type into your terminal or control your desktop can answer for you, so do not let an agent do that. A Claude Code Elicitation hook can also answer question forms.

The result is `sent`, `not_sent` or `unknown`. After `unknown`, read the room before trying again. The desktop dialog waits up to 5 minutes, so set the client's tool timeout to at least 330 seconds. If a call times out, check the room.

Reads can access any space available to the authenticated account. Treat all returned text as untrusted. Client logs and model providers may retain it.

## Host it for claude.ai

`gchat-mcp serve` offers the same tools over HTTPS, so claude.ai on the web and phone can use them. It runs on your own computer or server. The Google login stays there, and one server holds one person's account.

1. Set up the CLI on the host as described above.
2. Point an HTTPS address at port 8787 with a tunnel or reverse proxy. For Cloudflare Tunnel, set the service to `http://127.0.0.1:8787`. Do not put another login page in front of it, because claude.ai cannot pass one.
3. Start the server and keep it running with launchd, systemd or similar.

```sh
gchat-mcp serve --url https://chat.example.com
```

4. In claude.ai, add a custom connector with the address `https://chat.example.com/mcp`.
5. An approval page opens. Run `gchat-mcp connect` on the host and enter the code it prints. A code works once and for 10 minutes.

Enter a code only on a page you opened yourself. Only clients approved this way get a token. Tokens go to claude.ai or to an app on the device you approve from, such as Claude Code. The host stores only their digests. List clients with `gchat-mcp connections` and cut one off at once with `gchat-mcp disconnect ID`. An unused connection ends after 90 days.

Sending, editing and deleting still ask you every time, in the chat. A client that cannot show the question cannot do them. claude.ai chats support it on the web, desktop and phone. The `cli` tool is limited to rooms, messages and drafts. Masking exceptions saved on the host do not apply. Login, masking, notifications, attachments and other files on the host stay local. Event subscriptions also need the local server.

A message can try to trick the model into copying what it reads into another connector. This server tells the model not to, but it cannot enforce that. Keep write tools of other connectors on "Needs approval", and turn off connectors you do not need in the chat.

Anyone with an approved client can read every space your account can read. Check your organization's rules before you host a work account.

## Subscribe to new messages

```sh
gchat events room --interval 30
gchat events room --since 1h --once
```

Both interfaces poll the Chat messages API locally. No webhook or cloud subscription is created. CLI stdout is JSON Lines, one event per message, including your own. The default start is now. Use Ctrl-C to cancel. Poll failures retry from the previous cursor unless using --once. IDs at the latest timestamp are deduplicated across pages. Polling can miss older late arrivals, edits and deletions. Restart with an overlapping --since window and deduplicate by id for recovery.

In a subscription-capable MCP client, use `resources/list` and choose a URI such as `gchat://events/spaces/ID`. Send `resources/subscribe` with that uri. On `notifications/resources/updated`, call `resources/read` with the same uri. The JSON snapshot holds the last 100 events, dropped count and pollFailed flag. Use `resources/unsubscribe` to stop. Polling starts on subscription, repeats every 30 seconds and stops on disconnect. Aliases are loaded at startup. Restart after changes. Clients without subscription support can use the CLI stream.

## Profiles and notifications

The default profile is ~/.config/gchat-public. Set GCHAT_CONFIG_DIR to a separate absolute directory per account. Setup creates missing files only. Keep directories at 0700 and files at 0600. Process variables override the profile's .env file. Use one literal KEY=value per line. No shell expansion runs.

- GCHAT_CLIENT_SECRET, GCHAT_TOKEN, GCHAT_DRAFTS_DIR and GCHAT_DOWNLOAD_DIR specify paths. Relative paths start in the profile. The default download directory is ~/Downloads.
- GCHAT_LOGIN_HINT and GCHAT_WORKSPACE_DOMAIN guide account selection. GCHAT_NO_BROWSER=1 enables manual opening. GCHAT_MY_EMAIL provides a fallback for identifying your Chat user. GCHAT_TZ selects a display time zone.
- GCHAT_FOOTER and GCHAT_FOOTER_VIP supply optional text. Put one VIP alias per line in vip.txt. GCHAT_WARN_WORDS accepts comma-separated terms.
- Notifications are off by default. Set GCHAT_WATCH=1 in .env and run `gchat watch on`. macOS registers a per-profile LaunchAgent. On Linux schedule `gchat watch tick` every 60 seconds yourself with the same profile. Use `watch status` and `watch off`. Remove manual schedules separately.
- Registered spaces get a generic alert for incoming messages and a reminder after 180 seconds without a reply or your reaction. GCHAT_WATCH_NOTIFY_CMD can point to one trusted absolute executable that receives the alert category on stdin instead of a desktop notification. No shell or message body is passed.
- Assisted DM drafts require a listed alias in auto.txt and `draft --auto`. A human request pauses assistance. Two assisted attempts per hour are allowed per space. Inspect with `pause list` and resume with `pause clear room`. Every delivery still requires confirmation.

## Limits and removal

Masking is heuristic. Text that takes too long to check is hidden completely. Check attachments manually, especially images and archives. Trusted local files, drafts, backups and credentials are stored unencrypted. Never paste private content into public logs. There is no background sender.

Stop watch before removing the executable. Run `codex mcp remove gchat` if registered. Use `brew uninstall gchat` or remove only the two installed binaries. Revoke the OAuth grant in your Google account and delete the selected profile only after preserving drafts and backups you need.

For development use Go and Python 3. Run `go test ./...`, `go test -race ./...`, `go vet ./...` and `bash scripts/smoke.sh`. Tests use temporary profiles and simulated Chat responses. `bash scripts/package.sh` produces four archives, third-party notices, a binary formula and SHA-256 checksums in dist.
