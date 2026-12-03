# n8n-tui

**A fast and intuitive terminal app for [n8n](https://n8n.io).**

https://github.com/user-attachments/assets/b8c18eae-3540-459d-b6c5-7e327f91b506

Look after your n8n workflows without opening a browser:

- See every workflow, and switch any of them on or off with one key.
- Browse execution history and open any run to see exactly what each node did, including the error on the node that failed.
- Fire a workflow’s webhook with your own JSON payload and read the response.
- Watch executions stream in live as they run.
- Check whether the instance, its database and your API key are all healthy.
- Switch between several n8n instances (production, staging, local…).

It’s a single binary with nothing else to install. It starts instantly and only talks to n8n’s official REST API.

![Workflows view showing activation states, tags, and the selected workflow’s webhook and nodes](docs/screenshots/workflows.png)

*Screenshots show the app rendered with sample data.*

---

**Contents:**

- [Quick start](#quick-start)
- [A two-minute tour](#a-two-minute-tour)
- [The views](#the-views)
- [Keyboard shortcuts](#keyboard-shortcuts)
- [Configuration](#configuration)
- [Troubleshooting](#troubleshooting)
- [What n8n-tui can and can’t do](#what-n8n-tui-can-and-cant-do)
- [Development](#development)

---

## Quick start

### 1. Install

**Download a binary (no Go installation needed):** open the
[latest release](https://github.com/kaypee90/n8n-tui/releases/latest) and choose
the archive matching your system:

| System | Archive suffix |
|--------|----------------|
| macOS, Apple Silicon | `darwin_arm64.tar.gz` |
| macOS, Intel | `darwin_amd64.tar.gz` |
| Linux, Intel/AMD 64-bit | `linux_amd64.tar.gz` |
| Linux, ARM64 | `linux_arm64.tar.gz` |
| Windows, Intel/AMD 64-bit | `windows_amd64.zip` |
| Windows, ARM64 | `windows_arm64.zip` |

Download an archive from the release’s **Assets** list, rather than GitHub’s
automatic **Source code** archives. `amd64` means Intel/AMD 64-bit; `arm64` means
Apple Silicon or another 64-bit ARM CPU. On macOS/Linux, `uname -m` reports
`x86_64` for `amd64` and `arm64` or `aarch64` for `arm64`.

Each archive includes the executable, README and license. The examples below use
`0.1.0`; replace the filename with the version and platform you downloaded.

<details>
<summary>Install on macOS or Linux</summary>

In the directory containing the downloaded archive, extract it and install the
binary in your user’s executable directory. This example is for an Apple
Silicon Mac; use the matching filename from the table for other systems:

```sh
tar -xzf n8n-tui_0.1.0_darwin_arm64.tar.gz
mkdir -p "$HOME/.local/bin"
install -m 755 n8n-tui "$HOME/.local/bin/n8n-tui"
export PATH="$HOME/.local/bin:$PATH"
n8n-tui --version
```

Add `export PATH="$HOME/.local/bin:$PATH"` to your shell startup file, such as
`~/.zshrc` or `~/.bashrc`, to keep the command available in new terminals.
You can also run the extracted binary directly with `./n8n-tui`.
</details>

<details>
<summary>Install on Windows (PowerShell)</summary>

In the directory containing the downloaded ZIP, extract it and run the executable:

```powershell
Expand-Archive .\n8n-tui_0.1.0_windows_amd64.zip -DestinationPath .\n8n-tui
Set-Location .\n8n-tui
.\n8n-tui.exe --version
```

To run `n8n-tui` from any directory, move the extracted folder to a permanent
location and add that folder to your **user Path** environment variable (search
Windows for **Edit environment variables for your account**). Open a new
terminal after changing Path. Without a Path change, run `.\n8n-tui.exe init`
and `.\n8n-tui.exe` from the extracted folder for setup and normal use.
</details>

<details>
<summary>Verify a download or upgrade an existing installation</summary>

Download `checksums.txt` from the **same release** as your archive. Compute the
archive’s SHA-256 hash and compare it with that filename’s entry in the file:

- **macOS:** `shasum -a 256 n8n-tui_0.1.0_darwin_arm64.tar.gz`
- **Linux:** `sha256sum n8n-tui_0.1.0_linux_amd64.tar.gz`
- **PowerShell:** `Get-FileHash .\n8n-tui_0.1.0_windows_amd64.zip -Algorithm SHA256`

To upgrade, quit n8n-tui, download and extract the newer archive for your system,
then replace the installed executable. Run `n8n-tui --version` to confirm the
update. Your configuration is stored separately and is preserved; you do not
need to run `init` again.
</details>

**Or install with Go 1.24 or newer:**

```sh
go install github.com/kaypee90/n8n-tui/cmd/n8n-tui@latest
```

This puts `n8n-tui` in `$(go env GOPATH)/bin`. Make sure that directory is on your `PATH`.

<details>
<summary>Or build from source</summary>

```sh
git clone https://github.com/kaypee90/n8n-tui.git
cd n8n-tui
CGO_ENABLED=0 go build -ldflags "-s -w -X main.version=$(git describe --tags --always)" -o n8n-tui ./cmd/n8n-tui
./n8n-tui --version
```

The result is a single static binary. It runs on Linux, macOS and Windows (native terminals or WSL). Set `GOOS`/`GOARCH` to cross-compile.
</details>

### 2. Create an n8n API key

In the n8n web app, open **Settings → n8n API** and click **Create an API key**. Copy the key: n8n only shows it once.

> No n8n instance to try this on? Start one locally with Docker:
> ```sh
> docker run -it --rm -p 5678:5678 docker.n8n.io/n8nio/n8n
> ```
> Then open http://localhost:5678, create the owner account, and create the API key.

### 3. Connect

Run the setup wizard. It asks for your n8n address and API key, checks that they work, and saves them:

```sh
n8n-tui init
```

Then start the app:

```sh
n8n-tui
```

If you run `n8n-tui` before setting anything up, it offers to start the wizard for you.

> **Just trying it out?** Skip the config file and pass the details as environment variables:
> ```sh
> N8N_URL=http://localhost:5678 N8N_API_KEY=your-key n8n-tui
> ```

---

## A two-minute tour

When n8n-tui starts you see the **Workflows** view shown above:

- **Header (top):** the instance you’re connected to, and the seven views. Press a number to jump to one.
- **Main area:** the current view. The pane with the highlighted border and `▶` has focus.
- **Footer (bottom):** the latest message, then the most useful keys *for this view*. You don’t need to memorise anything: the footer always tells you what you can do.

Try this:

1. Move with **↑/↓** (or `j`/`k`). The right-hand pane shows the selected workflow.
2. Press **enter** to see that workflow’s executions.
3. Press **enter** on an execution to open the **inspector**. The node that failed is already selected, with its error on the right.
4. Press **esc** to go back.
5. Press **?** at any time for every shortcut…