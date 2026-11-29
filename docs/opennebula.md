# Lodger on OpenNebula

How Lodger works with OpenNebula, the quirks it handles for you, and what has been tested. For running it, see the [README](../README.md).

## How it works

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

## Tested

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

### OpenNebula 7.4

Checked on 2026-11-29 against OpenNebula 7.4.1 (miniONE 7.4.2 in an Ubuntu 24.04 VM) as a normal user in a group with a quota, with the same build and no changes to Lodger:

- [x] images, networks and quota; the MAC-only network struck through, and a machine on a network whose first range is MAC-only got an IP from the second range
- [x] three simultaneous creates on that network got three different addresses
- [x] waiting for `READY=YES` through OneGate (about 13 seconds after RUNNING), ssh with the chosen key, stop and start
- [x] custom CPU, memory and a bigger first disk (2 CPU, 1.5 GB and 3 GB in the guest)
- [x] resize while running and while stopped, seen in the guest
- [x] attaching and detaching a volatile disk (`/dev/vdb`)
- [x] restore points: saved while running, refused while running, restored while powered off with the file contents back; a snapshot counted the root disk toward `SYSTEM_DISK_SIZE`, as on 6.10
- [x] saving a stopped machine as an image, a machine made from it, and deleting the image refused while it was in use
- [x] importing Ubuntu 24.04 from a URL and logging in as `ubuntu`, with cloud-init's OpenNebula datasource

