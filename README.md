# Lodger

Lodger is a small web UI for people who rent a slice of someone else's cloud. Your provider gives you a group, project or pool, usually a quota, and API credentials; Lodger runs on your own machine with those credentials and lets you create a machine, follow it while it boots and copy the SSH command to reach it. You don't need to know what a template, a context or an address range is, and your provider doesn't have to install anything.

Engines: OpenNebula, Incus and Proxmox VE.

![A running machine in Lodger: its route from queued to running, the SSH command to copy, its disks and details](docs/screenshots/machine.png)

## What it does

- **Create a machine** from your provider's images, in a preset size or your own CPU, memory and disk, on a network that can actually give it an address. Choices that would fail, such as a size over your quota or a network that only hands out MAC addresses, are struck through with the reason.
- **Follow it until you can log in.** Every machine shows one route: queued, preparing its disk, booting, running. Running means booted, not just started, wherever the cloud can tell.
- **Connect.** The SSH command with the image's user, ready to copy, and a note when the address is private and you need your VPN or a jump host.
- **Look after it.** Stop and start, change CPU and memory, add and remove empty disks, save restore points and go back to one, save a stopped machine as an image to make more like it, and delete it.
- **Bring your own OS.** Import a cloud image from a URL (OpenNebula) or from an image server (Incus), and create machines from it like from your provider's images.
- **Stay within bounds.** Where your provider sets a quota, it's shown and checked before anything is created or grown.

## What it doesn't do

Lodger is for the tenant, not for whoever runs the cloud. It doesn't manage templates, networks, users, groups, quotas or permissions; it doesn't set up firewalls, a VPN or a jump host; and it isn't a hosted service. It runs on your own computer, for you, with your own credentials.

| | |
|---|---|
| ![The machine list with the route of each machine](docs/screenshots/machines.png) | ![A new machine being prepared](docs/screenshots/booting.png) |
| ![Creating a machine](docs/screenshots/new-machine.png) | |

## Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install stijnie2210/tap/lodger
lodger -demo
```

Use the full name like this; Homebrew then trusts the formula by itself.

Or download the archive for your system from the [releases](../../releases) (macOS, Linux or Windows, arm64 or amd64), unpack it and try the demo:

```sh
tar xzf lodger-v0.2.2-darwin-arm64.tar.gz
cd lodger-v0.2.2-darwin-arm64
./lodger -demo
```

On Windows (from v0.3.0 on), in PowerShell:

```powershell
Expand-Archive lodger-v0.3.0-windows-amd64.zip .
cd lodger-v0.3.0-windows-amd64
.\lodger.exe -demo
```

Open http://127.0.0.1:7878. The demo is a pretend cloud with a few machines, three networks and a quota, so you can try everything without credentials.

To check that a download comes from this project (releases from v0.2.1 on are signed), verify the signature on the checksums with [minisign](https://jedisct1.github.io/minisign/) and the public key in [`minisign.pub`](minisign.pub), then the checksum of your archive:

```sh
minisign -V -p minisign.pub -m SHA256SUMS
shasum -a 256 -c SHA256SUMS --ignore-missing
```

From v0.2.2 on, every archive also has a build attestation from GitHub, which shows it was built by this repository's release workflow from a tagged commit. With the GitHub CLI:

```sh
gh attestation verify lodger-v0.2.2-darwin-arm64.tar.gz -R stijnie2210/lodger
```

On macOS, a file downloaded with a browser is quarantined and the binary isn't signed by Apple (Homebrew doesn't have this problem). Remove the quarantine once with `xattr -d com.apple.quarantine lodger`, or download with `curl`.

On Windows, `lodger.exe` isn't code-signed. If Smart App Control is on (Windows Security, App & browser control), Windows refuses to start it with "An Application Control policy has blocked this file", and unblocking the file doesn't change that. With Smart App Control off, it runs. Lodger is a command-line program, so start it from PowerShell or Windows Terminal; a double-click in Explorer gets SmartScreen's "Windows protected your PC" instead.

To build it yourself you need Go 1.27 and Node 24: `make build`, then `./lodger -demo`.

## Use it with OpenNebula

Put your OpenNebula login in `~/.one/one_auth` as `username:password`, readable only by you. Typing it into an editor keeps it out of your shell history:

```sh
mkdir -p ~/.one && touch ~/.one/one_auth && chmod 600 ~/.one/one_auth
nano ~/.one/one_auth
./lodger -endpoint https://cloud.example.net/RPC2
```

On Windows the file is `%USERPROFILE%\.one\one_auth`; files in your user folder are already readable only by you:

```powershell
mkdir $env:USERPROFILE\.one
notepad $env:USERPROFILE\.one\one_auth
.\lodger.exe -endpoint https://cloud.example.net/RPC2
```

Lodger prints a link like `http://127.0.0.1:7878/#token=…`; open it once and your browser stays let in (see [Security](#security)).

`-endpoint` is your provider's XML-RPC address; it's required, and Lodger ignores `ONE_XMLRPC` on purpose, so a variable you exported for the CLI never points it at a cloud you didn't name. `-auth` reads the login from another file (default `$ONE_AUTH`, else `~/.one/one_auth`). Lodger logs the OpenNebula version it connected to. It has been tested with OpenNebula 6.10 and 7.4.

How it works, the OpenNebula quirks it handles and what has been tested: [docs/opennebula.md](docs/opennebula.md).

## Use it with Incus

Lodger talks to Incus as a client restricted to one project, the way a provider gives a tenant access. You need a client certificate your provider trusted for your project, and the server's certificate, so Lodger knows it talks to the right server.

```sh
./lodger -engine incus -endpoint https://incus.example.net:8443 -project acme \
  -cert ~/.config/lodger/incus.crt -key ~/.config/lodger/incus.key \
  -server-cert ~/.config/lodger/incus-server.crt
```

Your key and an SSH server go in through cloud-init, so use images with cloud-init (the `cloud` variants); others are shown struck through. It has been tested with Incus 6.0.

How it works, what your provider has to allow (snapshots for restore points, nesting for some containers) and what has been tested: [docs/incus.md](docs/incus.md).

## Use it with Proxmox VE

Lodger works in one resource pool, with an API token your provider made for you (or you made yourself in Proxmox under Datacenter, Permissions, API Tokens). Put the token in a file, readable only by you, as one line `user@realm!tokenid=secret`:

```sh
./lodger -engine proxmox -endpoint https://pve.example.net:8006 -pool acme \
  -auth ~/.config/lodger/proxmox.token
```

If your provider's Proxmox uses its own certificate rather than one from a trusted authority, add `-server-cert` with the certificate your provider gave you (`pve-ssl.pem`), so Lodger knows it talks to the right server.

Images are the templates you may clone; they need a cloud-init drive. Proxmox has no quota per pool, so Lodger shows what you use without a limit. It has been tested with Proxmox VE 9.3.

How it works, what your provider has to set up and what has been tested: [docs/proxmox.md](docs/proxmox.md).

## Options

| Flag | Default | |
|---|---|---|
| `-addr` | `127.0.0.1:7878` | Where the web UI listens |
| `-read-only` | off | Only look: Lodger refuses every change and the UI hides those actions. Use it the first time you point Lodger at a cloud that matters |
| `-demo` | off | Use the demo engine instead of a cloud |
| `-version` | | Print the version and exit |
| `-token-file` | `lodger/token` in your user config folder | Where the token that lets your browser in is kept; created on first start |
| `-engine` | `opennebula` | `opennebula`, `incus` or `proxmox` |
| `-endpoint` | none, required | The cloud's API address |
| `-auth` | `~/.one/one_auth` | OpenNebula: file with `user:password`. Proxmox: file with your API token |
| `-project`, `-cert`, `-key` | | Incus: your project, client certificate and key |
| `-pool` | | Proxmox: your resource pool |
| `-server-cert` | | The server's certificate (PEM), so Lodger knows it talks to the right server. Required for Incus; for Proxmox when its certificate isn't from a trusted authority |

Lodger offers the public keys in `~/.ssh/*.pub` and, on OpenNebula, the keys in your OpenNebula profile.

## Security

Lodger acts with your cloud credentials, so its API only answers with a token. On first start Lodger makes a random token, keeps it in a file only you can read, and prints a link with it after `#`, a part of the address browsers never send to a server. Opening that link stores the token for that address in your browser and takes it out of the address bar. Other programs and other users on the same computer can reach the port, but not without the token. The demo needs no token, because it has no cloud login to protect. To log every browser out, delete the token file and restart Lodger.

Lodger doesn't use your system's keychain. Your cloud login stays in the file you point it at (`~/.one/one_auth`, your Proxmox token file, your Incus key), and Lodger only reads it at start. Anyone who can read your files can use those credentials. On a shared computer, give each person their own user account and keep the file readable only by you; Lodger warns at start on macOS and Linux when it isn't.

Keep Lodger on localhost, which is the default: over the network the token travels over plain http. To report a security problem, see [SECURITY.md](SECURITY.md).

Against web pages you visit while Lodger runs, it only answers requests for its own host name (DNS rebinding), refuses writes that come from another site, can't be put in a frame, and loads no scripts or styles from anywhere but itself.

Names and settings on machines come from your cloud, and in a group other people can set them. Lodger shows them as text and builds the SSH command only from a plain login name and a plain IP address; when a machine's settings don't fit that, it shows no command and says why. It warns at start when your OpenNebula endpoint uses plain http or when your credentials file is readable by others.

It shows your own machines by default; under Group it also shows your group's, and it can change or delete any machine your account may change, including machines others in your group made. Point it at a test cloud first, or start with `-read-only`.

Some changes need Lodger to stay connected while they run: resizing a running machine stops it and starts it again from Lodger. Don't resize the machine your own connection to the cloud runs through, such as the VPN or firewall VM you reach the API over; once it stops, Lodger can't reach the cloud to start it again.

## Status

Early. Everything works against the built-in demo engine and has been run against OpenNebula 6.10 (a miniONE lab and a provider's 6.10.5 with Ceph and Open vSwitch), OpenNebula 7.4 (a miniONE lab), Incus 6.0.5 and Proxmox VE 9.3.1 (a lab), as a normal tenant. The engine pages list what exactly was tested. The Windows builds (arm64, and amd64 under emulation) were run on Windows 11 against the OpenNebula 6.10 lab.

## Development

```sh
make dev-api    # demo engine on :7878
make dev-web    # Vite on :5173, proxies /api to :7878
make test       # Go tests and the TypeScript check
make vulncheck  # govulncheck, failing on anything Lodger reaches except the accepted Incus server advisories
make dist       # release archives for macOS, Linux and Windows in dist/
./scripts/brew-formula.sh v0.3.0   # the Homebrew formula for a release; the release workflow pushes it to stijnie2210/homebrew-tap
```

The Go code is in `internal/`: `cloud` is the engine-neutral model, `opennebula`, `incus`, `proxmox` and `demo` are engines, `server` is the HTTP API. The web UI is in `web/` (Vue 3, TypeScript, Vite) and is embedded in the binary from `web/dist`.

## License

Apache License 2.0, see [LICENSE](LICENSE).
