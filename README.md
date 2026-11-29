# Lodger

Lodger is a small web UI for people who rent a slice of someone else's cloud. Your provider gives you a group, a quota and API credentials; Lodger runs on your own machine with those credentials and lets you create a machine, follow it while it boots and copy the SSH command to reach it. You don't need to know what a template, a context or an address range is, and your provider doesn't have to install anything.

Engines: OpenNebula (6.10 and later) and Incus.

![A running machine in Lodger: its route from queued to running, the SSH command to copy, its disks and details](docs/screenshots/machine.png)

## What it does

- **Create a machine** from your provider's images, in a preset size or your own CPU, memory and disk, on a network that can actually give it an address. Choices that would fail, such as a size over your quota or a network that only hands out MAC addresses, are struck through with the reason.
- **Follow it until you can log in.** Every machine shows one route: queued, preparing its disk, booting, running. Running means booted, not just started, wherever the cloud can tell.
- **Connect.** The SSH command with your key's user, ready to copy, and a note when the address is private and you need your VPN or a jump host.
- **Look after it.** Stop and start, change CPU and memory, add and remove empty disks, save restore points of its root disk and go back to one, save a stopped machine as an image to make more like it, and delete it.
- **Bring your own OS.** Import a cloud image from a URL (OpenNebula) or from an image server (Incus), and create machines from it like from your provider's images.
- **Stay within bounds.** Your quota is shown and checked before anything is created or grown.
- **Look without touching.** `-read-only` refuses every change, for the first time you point Lodger at a cloud that matters.

## What it doesn't do

Lodger is for the tenant, not for whoever runs the cloud. It doesn't manage templates, networks, users, groups, quotas or permissions; it doesn't set up firewalls, a VPN or a jump host; and it isn't a hosted service. It runs on your own computer, for you, with your own credentials.

| | |
|---|---|
| ![The machine list with the route of each machine](docs/screenshots/machines.png) | ![A new machine being prepared](docs/screenshots/booting.png) |
| ![Creating a machine](docs/screenshots/new-machine.png) | |

## Status

Early. The whole flow works against the built-in demo engine and has been run against OpenNebula 6.10.0.1 (Community Edition, miniONE) as a normal user in a group with a quota, against a provider's OpenNebula 6.10.5 (Ceph, Open vSwitch), and against Incus 6.0.5. See [Verifying on OpenNebula 6.10](#verifying-on-opennebula-610) and [Verified on Incus](#verified-on-incus) for what that covered.

## Install

Download the archive for your system from the [releases](../../releases), unpack it and run the demo:

```sh
tar xzf lodger-v0.2.0-darwin-arm64.tar.gz
cd lodger-v0.2.0-darwin-arm64
./lodger -demo
```

Open http://127.0.0.1:7878. The demo has a public, a private and a MAC-only network, a 16 CPU / 32 GB quota and a few machines, one of which failed while booting. It offers the public keys in `~/.ssh/*.pub`. There are builds for macOS and Linux, on Apple silicon / arm64 and Intel / amd64; `SHA256SUMS` has their checksums.

On macOS, a file downloaded with a browser is quarantined, and the binary isn't signed. Remove the quarantine once with `xattr -d com.apple.quarantine lodger`, or download with `curl`.

### Build from source

Requirements: Go 1.27 and Node 24.

```sh
make build
./lodger -demo
```

## Use it with OpenNebula

```sh
echo 'username:password' > ~/.one/one_auth
chmod 600 ~/.one/one_auth
./lodger -endpoint https://cloud.example.net/RPC2
```

| Flag | Default | |
|---|---|---|
| `-addr` | `127.0.0.1:7878` | Where the web UI listens |
| `-endpoint` | none, required | OpenNebula XML-RPC endpoint. Lodger ignores `ONE_XMLRPC` on purpose, so a variable you exported for the CLI never points it at a cloud you didn't name |
| `-auth` | `$ONE_AUTH`, else `~/.one/one_auth` | File with `user:password` |
| `-demo` | off | Use the demo engine instead |
| `-read-only` | off | Only look: Lodger refuses to create, stop, start or delete machines and disks, and the UI hides those actions. Use it the first time you point Lodger at a cloud that matters |

On start Lodger logs the OpenNebula version it connected to.

Lodger acts with your cloud credentials. It shows your own machines by default; under Group it also shows your group's, and it can delete any machine your account may delete, including machines other people in your group made. Point it at a test cloud first, or start with `-read-only`.

Some changes need Lodger to stay connected while they run: resizing a running machine stops it and then starts it again from Lodger. Don't resize the machine your own connection to the cloud runs through, such as the VPN or firewall VM you reach the API over: once it stops, Lodger can't reach the cloud to start it again. It only answers requests for its own host name (against DNS rebinding) and refuses cross-origin writes, but anyone who can reach the port can act as you. Keep it on localhost.

## Use it with Incus

Lodger talks to Incus as a client restricted to one project, the way a provider gives a tenant access. You need a client certificate that the provider trusted for your project, and the server's certificate so Lodger knows it talks to the right server.

```sh
./lodger -engine incus -endpoint https://incus.example.net:8443 -project acme \
  -cert ~/.config/lodger/incus.crt -key ~/.config/lodger/incus.key \
  -server-cert ~/.config/lodger/incus-server.crt
```

| Flag | |
|---|---|
| `-engine incus` | Use the Incus engine (the default is `opennebula`) |
| `-endpoint` | The Incus API, usually `https://<host>:8443` |
| `-project` | Your project |
| `-cert`, `-key` | Your client certificate and key (PEM) |
| `-server-cert` | The server's certificate (PEM) |

What Lodger does on Incus:

- **Containers and VMs**, decided by the image. Only images with cloud-init (cloud variants, and official Ubuntu images) can receive your SSH key; other images are shown struck through.
- **Your key and an SSH server go in through cloud-init**, which also installs `openssh-server`. A machine counts as running only when `cloud-init status --wait` says it's done, so the SSH command works the first time. An Incus VM restarts once during its first boot; Lodger keeps showing it as booting.
- **Custom sizes** set `limits.cpu` and `limits.memory`, and a disk size on the root device. VMs start at the 10 GB Incus gives by default; a container's disk can only be sized on storage drivers that enforce it, not on `dir`.
- **Quota** comes from the project's `limits.cpu`, `limits.memory` and `limits.instances`; Lodger sets `limits.cpu` and `limits.memory` on every machine it creates, which projects with limits require.
- **Networks** are the managed networks your project can use. A restricted client can't read a network's config, so Lodger reads its subnet from the network's state. Incus leaves addressing to DHCP, so the number of free addresses is unknown.
- **Extra disks are custom volumes** in the project's pool: a block volume for a VM, a filesystem mounted at `/mnt/data-N` for a container (on a `dir` pool its size isn't enforced). Removing a disk deletes its volume. They count toward `limits.disk`.
- **Restore points are instance snapshots.** Restoring needs a stopped machine. Where the server supports `instance_snapshot_disk_only_restore`, Lodger restores only the disk; otherwise Incus restores the whole instance, including its devices, so Lodger only does that when the devices are the same as in the restore point, and never detaches a disk you added since. After such a full restore it puts the machine's CPU and memory limits back to what they were just before, so a restore never quietly changes the machine's size. Custom volumes (extra disks) aren't included. A restricted project blocks snapshots unless the provider sets `restricted.snapshots=allow`; Lodger reads that from the project and says so on the machine page.
- **Resizing** sets `limits.cpu` and `limits.memory`. A container gets the new size live, without a restart; a running VM is stopped, resized and started again. Checked in the lab: a container went to 2 CPU and 1.5 GB with its uptime running on; a VM restarted and came back with 2 CPU and 1.5 GB.
- **Saving as an image** publishes a stopped instance (`incus publish`) with the property `lodger.saved-from`; Lodger only deletes images that carry it. A restricted project allows this even when it blocks snapshots. Machines made from the image get their own hostname and key through cloud-init, and their own machine ID: a container is created stopped and gets an empty `/etc/machine-id` before its first boot, so systemd makes a new one; a VM resets it once through cloud-init early in its first boot, and asks DHCP for an address by MAC address, because that first boot still runs with the copied ID (without it, two VMs from the same image got the same address in the lab). In a VM the journal moves to the new ID after its first restart.
- **Importing an OS** pulls an image from an image server by its name there (such as `debian/13/cloud`), as a container or a VM, and marks it `lodger.imported-from`. The server is `images.linuxcontainers.org` unless you give another simplestreams server over https, such as your own mirror; Canonical's `cloud-images.ubuntu.com` is published for LXD and Incus sees no images there. Incus downloads the image itself; while it does, Lodger lists it as downloading. The login user follows the image's cloud-init: on images.linuxcontainers.org that is `cloud-user` for Rocky Linux and CentOS and `sles` for openSUSE.
- **Stopping and deleting** stop a running machine gracefully (up to 60 seconds); deleting then removes it, together with the volumes of its extra disks. If the machine doesn't shut down in time, deleting forces it off, unless a disk Lodger didn't make (a volume your provider attached) is attached: that one is kept, so Lodger leaves the machine running and says why. Starting a stopped machine (also after a resize) is followed through cloud-init again, so it counts as running only when this boot has finished.

For providers: on an Ubuntu 24.04 or later host, unprivileged containers with a recent systemd (Debian 13, for instance) can hang on `systemd-networkd` because of AppArmor's restriction on unprivileged user namespaces; they never get an IPv4 address. Setting `security.nesting=true` (in a restricted project together with `restricted.containers.nesting=allow`) fixes that. Lodger shows such a machine as booting, not running.

## What Lodger does for you on OpenNebula

- **Machines get an address.** If the first free address range on a network is MAC-only, OpenNebula hands out a MAC without an IP. OpenNebula 6.10 ignores `AR_ID` on a NIC, so Lodger picks the first free IP of the first IP range itself and sets it on the NIC. Networks that can't give an address at all are greyed out.
- **The template's context survives.** Passing your own `CONTEXT` when instantiating replaces the template's whole context. Lodger merges instead: it keeps the template's keys, drops `ETHx_*` of the NIC it replaces, and sets `NETWORK=YES`, your chosen key and `SET_HOSTNAME`.
- **Escaping is safe.** The extra template goes over the API as XML, because the string form in the Go client escapes values with both quotes and newlines wrongly.
- **Running means the machine finished booting, where OpenNebula can tell.** OpenNebula calls a VM running when the hypervisor has started it; the guest may still be running its first-boot scripts. Unless the template decides `REPORT_READY` itself, Lodger asks for it (`REPORT_READY=YES`, `TOKEN=YES` in the context). When OpenNebula then gives the machine a OneGate endpoint, Lodger waits for the guest to report `READY=YES` before it shows the machine as running (and gives up after five minutes, with a notice). Before starting a stopped machine it resets `READY`, so a restart is followed the same way. Lodger also asks the OneGate endpoint itself, at most once a minute: if it answers with a server error (a provider's OneGate can be configured but down), nothing can report `READY`, so Lodger doesn't wait. An endpoint Lodger can't reach from your computer doesn't count as down, because the machine may still reach it. Without a working OneGate there's no signal, and for the first ten minutes the connect hint says the first boot may still be running.
- **Stop is a graceful power-off** (ACPI) and start resumes the machine; how long a stop takes depends on the guest.
- **Delete is a graceful terminate.** If the guest doesn't shut down and OpenNebula gives up (it then returns the machine to running, unless the provider's KVM driver forces it with `FORCE_DESTROY`), Lodger forces it off with `terminate-hard`, because everything goes with the machine anyway. Not when a persistent image is attached: that disk is kept after deleting, so Lodger won't cut the power on it, and says so instead.
- **Extra disks are volatile disks** (`TYPE=fs`, `DEV_PREFIX=vd`), empty and unformatted, that live and die with the machine. They count toward the `SYSTEM_DISK_SIZE` quota. While OpenNebula hotplugs a disk the machine shows as busy.
- **Restore points are disk snapshots of the root disk** (`one.vm.disksnapshotcreate`), which works while the machine runs on storage that supports it (Ceph, qcow2). Restoring reverts the disk and needs a stopped machine. A snapshot counts the root disk's full size toward a disk quota: on qcow2 storage toward `SYSTEM_DISK_SIZE`, on Ceph toward the image datastore's quota. Lodger checks it fits in the tighter of the two before saving one. Extra disks aren't included.
- **Resizing** a stopped machine changes `CPU`, `VCPU` and `MEMORY` at once (`one.vm.resize`, with quota enforced). A running machine is powered off gracefully, resized and resumed in the background; while that runs the machine shows as Resizing and can't be stopped or started. If it hasn't powered off after five minutes, Lodger stops waiting and doesn't resize it, and says so; the power-off may still finish later, so check whether you need to start it again.
- **Saving as an image** copies the root disk of a stopped machine with `disk-saveas` and makes a copy of the template the machine came from, pointing at that disk and with the machine's current size, marked `LODGER_SAVED_FROM`. New machines from it get your key, their own hostname and their own IP address through the context as usual, but share the source's `/etc/machine-id`, which Lodger can't reach on OpenNebula. The image counts toward the datastore quota; Lodger only deletes images it saved, and not while machines still use its disk.
- **Importing an OS** creates an image with `PATH` set to the URL in the datastore your provider's images use, so OpenNebula downloads it itself, and a template for it marked `LODGER_IMPORTED_FROM`, with 1 CPU, 1 GB, the login user you give and `REPORT_READY=NO`. Plain cloud images (Ubuntu, Debian and others) get your key and their network through cloud-init's OpenNebula datasource, but can't report that they finished booting, so Lodger shows the first-boot note instead of waiting.
- **Custom sizes** respect the template's `USER_INPUTS` ranges for `VCPU` and `MEMORY` when the provider set them. A custom disk size sets `SIZE` on the template's first disk (at least the image's size; persistent images aren't resized).
- **Quota is the tightest of user and group**, with `-1` resolved to the default quota and `-2` as unlimited. Sizes that don't fit are shown, struck through, with the reason.
- **Disk space is the tightest of `SYSTEM_DISK_SIZE` and the datastore quotas.** On Ceph, a machine's disk cloned from an image counts toward the image datastore's quota, which is often the one a provider sets.
- **The template's user inputs get their defaults.** Sunstone fills in a template's `USER_INPUTS` with their default values when you leave them alone; Lodger sends those same defaults, so a context value like `$DEPLOY_VENDOR_KEYS` resolves to what the provider intended instead of to an empty string. CPU, VCPU and memory come from the size you chose.

## Verifying on OpenNebula 6.10

Checked on 2026-11-29 against OpenNebula 6.10.0.1 (miniONE 6.10.3 in an Ubuntu 24.04 VM) as a normal user in a group with a quota, not as `oneadmin`. Also checked on 2026-11-29 against a provider's OpenNebula 6.10.5 (Ceph storage, Open vSwitch networks, a group datastore quota, a template with `USER_INPUTS`), first read-only and then with one machine: create on a private network whose range had leases scattered through it, ssh with the chosen key, stop, start, ssh again and delete. The template's user-input defaults arrived in the guest, and disk space came from the datastore quota. That template doesn't set `REPORT_READY`, so Lodger showed the machine as running about 13 seconds in. ssh worked right away, but the image's own first-boot scripts were still running at that point.

- [x] the client from OpenNebula 7.4.1 talks to a 6.10 server over XML-RPC
- [x] `template.instantiate` accepts the extra template as XML
- [ ] ~~a non-admin user may set `AR_ID` on a NIC~~: accepted but ignored, also for `oneadmin`; Lodger sets `IP` instead, which works for a normal user
- [x] `vmpool.infoextended` returns NIC addresses and the history record
- [x] `user.info` with id `-1` returns the current user, and a normal user may read their own group (for group quota)
- [x] the network pool includes address ranges, without `USED_LEASES` per range
- [x] stop (power-off) and start (resume), with ssh working again after the restart
- [x] `REPORT_READY` / `READY=YES` through OneGate, about 13 seconds after RUNNING in the lab
- [x] custom CPU, memory and a bigger first disk (2 CPU, 1.5 GB and 3 GB arrived in the guest, filesystem grown)
- [x] attaching and detaching a volatile disk as a normal user (appeared as `/dev/vdb`)
- [x] three simultaneous creates on a network whose first range is MAC-only got three different addresses
- [x] resize as a normal user: a running VM powered off, resized and resumed (1 to 2 CPU, 1 to 1.5 GB, seen in the guest), and a stopped one resized at once
- [x] deleting a machine whose guest ignores ACPI, with the driver set to `FORCE_DESTROY=no`: forced off with `terminate-hard` once OpenNebula gave up; with a persistent image attached, left running with a notice
- [x] saving a stopped machine as an image as a normal user (disk-saveas, a few seconds for 512 MB on qcow2), two machines made from it with the source's files, their own hostname and address, and deleting the image refused while they used it
- [x] restore points as a normal user: disk snapshots while running (qcow2, about 2 seconds), revert while powered off with the file contents back as they were, and delete; each snapshot counted 512 MB (the root disk) toward `SYSTEM_DISK_SIZE`
- [x] quota values `-1` (use the default quota) and `-2` (unlimited) are resolved as assumed, and the tightest of user and group wins (tested with a group CPU of `-1` against a default of 5, a group memory of `-2`, and a user limit of 2 machines under a group limit of 6)

## Verified on Incus

Checked on 2026-11-29 against Incus 6.0.5 (Ubuntu's package) with a client certificate restricted to one project with limits: images, networks and quota as a restricted client; creating a Debian 13 cloud container and an Ubuntu 24.04 cloud VM and ssh into both with the chosen key; stop, start and ssh again; a custom VM with 2 CPU, 1.5 GB and a 15 GB disk; an extra disk on both (a SCSI disk in the VM, a mount at `/mnt/data-1` in the container) and removing it; deleting them. Restore points on a Debian 13 container: blocked in the restricted project until `restricted.snapshots=allow`, then saved while running, refused while running and after a disk was added (Incus 6.0.5 has no disk-only restore), restored when stopped with the file contents back as they were, and deleted.

## Development

```sh
make dev-api    # demo engine on :7878
make dev-web    # Vite on :5173, proxies /api to :7878
make test       # Go tests and the TypeScript check
make vulncheck  # govulncheck, failing on anything Lodger reaches except the accepted Incus server advisories
make dist       # release archives for macOS and Linux in dist/
```

The Go code is in `internal/`: `cloud` is the engine-neutral model, `opennebula`, `incus` and `demo` are engines, `server` is the HTTP API. The web UI is in `web/` (Vue 3, TypeScript, Vite) and is embedded in the binary from `web/dist`.

## License

Apache License 2.0, see [LICENSE](LICENSE).
