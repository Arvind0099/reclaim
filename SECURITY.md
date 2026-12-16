# Security policy

Reclaim deletes files and can run with administrator rights, so security reports are taken seriously. Thank you for helping keep its users safe.

## Supported versions

Only the latest release gets security fixes. Please check that the problem still happens with the [latest release](https://github.com/Arvind0099/reclaim/releases/latest) before reporting it.

| Version | Supported |
|---|---|
| Latest 1.x release | Yes |
| Older releases | No, please update |

## Reporting a vulnerability

**Please do not open a public issue.** Report it privately through GitHub:

1. Go to the [Security tab](https://github.com/Arvind0099/reclaim/security) of this repository.
2. Click **Report a vulnerability** (or open [this link](https://github.com/Arvind0099/reclaim/security/advisories/new) directly).
3. Describe the problem, the Reclaim version, your Windows version, and the steps or a proof of concept to reproduce it.

You can expect an acknowledgement within a few days. Once the problem is confirmed, a fix is prepared in a private advisory and released as soon as possible, and you will be credited in the advisory unless you prefer not to be.

When testing, please use a virtual machine or a test folder, never other people's computers or data.

## Scope

Reports about these are especially welcome:

- **Guard bypass:** any way to make Reclaim delete, empty or move a protected path, such as Windows, program folders, a drive root, a profile folder itself, a folder the user protected in Settings, or Reclaim's own files, through the Space map, Folders or Search pages, custom cleanup folders, the command line or the local API. This includes tricks with short (8.3) names, junctions and symbolic links, alternate path forms, case, trailing dots or spaces.
- **Localhost and token bypass:** any way for a web page, another site open in the browser, or a DNS-rebinding attack to call the local API without the per-run token, or to read the token.
- **Path traversal:** escaping the folder being analyzed when deleting from the Folders tab, or making any API endpoint act on a path it should not.
- **Elevation issues:** anything that makes Reclaim run with administrator rights without a UAC prompt, lets a non-admin user get commands run as administrator through Reclaim (for example through the Restart as admin flow or the scheduled cleanup), or injects arguments into the commands the Tools page runs.
- **Protection lost:** any way to make Reclaim forget or ignore protected folders or "Never clean" items.
- **Script injection:** a file name, folder name or any other text on disk that runs as code in the page.
- **Update check:** anything that makes the update check send data other than a request for the latest release, or point users to a download that is not this repository's.

Usually out of scope:

- Attacks that need an attacker who can already run code as your user or as an administrator: they can delete files directly.
- A cleanup item deleting exactly what its label and note say it deletes. If you think a label or note is wrong or misleading, please open a normal issue.
- The SmartScreen warning for the unsigned exe.
- Other programs on the same PC slowing down or stopping the local server.

## How Reclaim is protected

For context, these are the defenses a report would get past:

- The server listens only on `127.0.0.1` and `::1`, refuses requests whose `Host` is not `localhost`, `127.0.0.1` or `::1`, and requires a random 128-bit token, created at each start, on every API call.
- Every user-chosen delete passes `protectedReason` in `guard.go`, and deletes from the Folders tab must also be inside the analyzed folder.
- The Cleanup page only accepts item IDs from a fixed list, never paths.
- The Tools page only runs a fixed list of Windows commands, and only when clicked.
- Administrator rights are requested only through the Windows UAC prompt.
