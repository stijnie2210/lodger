# Lodger on Proxmox VE

How Lodger works with Proxmox VE, what your provider has to set up, and what has been tested. For running it, see the [README](../README.md).

## How it works

- **You work in one resource pool.** Lodger shows and changes only the machines in the pool you name with `-pool`. It logs in with an API token, sent only over https.
- **Images are VM templates** you're allowed to clone. A template without a cloud-init drive is shown struck through, because Lodger can't put your key on it. Containers (LXC) aren't supported yet.
- **Creating a machine** makes a full clone of the template in your pool, on the pool's storage (as qcow2 where the storage keeps files), and sets the size, your key (`sshkeys`), DHCP (`ipconfig0`) and the network through cloud-init. A larger disk is grown before the first start. The login user is the template's `ciuser`.
- **Running means booted, where Proxmox can tell.** With the QEMU guest agent in the image, a machine counts as running when the agent answers with an address. Without it, Lodger takes the address from Proxmox's own IPAM (SDN with DHCP), shows the machine as running right away and says the first boot may still be busy. With neither, Lodger shows no SSH command and says why.
- **Quota:** Proxmox has no limits per pool, so Lodger shows what your pool uses, without a limit.
- **Networks** are the SDN vnets in your pool or that you may use. A subnet with a DHCP range can give a machine an address; one without is shown struck through.
- **Extra disks** are added to the running or stopped machine on the pool's storage (hotplug) and deleted completely when removed, unless a restore point still includes them; then Lodger says which.
- **Restore points are snapshots of the whole machine**, all disks included, without memory. Proxmox restores the machine's settings too, so Lodger only restores when the same disks are attached as in the restore point, and afterwards puts the CPU and memory back to what they were. The name you choose is kept in the snapshot's description; Proxmox gets a technical name, because it doesn't accept every name Lodger does. Storage that keeps raw files can't take snapshots; Lodger says so on the machine page.
- **Resizing** a stopped machine sets `cores` and `memory` at once; a running machine is shut down, resized and started again.
- **Saving as an image** clones a stopped machine into your pool, leaves out its data disks and SSH keys, and turns it into a template marked as saved by Lodger, which is the only kind of image Lodger deletes. Machines made from it are full copies with their own hostname, host keys and address, but they share the machine ID of the machine it was saved from.
- **Stopping and deleting** shut a machine down gracefully. If it doesn't shut down, deleting forces it off and removes it with its disks.
- **Each machine's status is read directly**, because Proxmox's cluster-wide list can lag up to ten seconds behind.

## For providers

What a tenant needs for Lodger to work fully:

- **An API token** for the tenant's user, without privilege separation or with the same rights.
- **A resource pool** with the tenant's machines, the storage for their disks and their SDN vnet (since Proxmox VE 9 a pool can hold storage and networks), and a role on `/pool/<pool>` with at least `VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.GuestAgent.Audit Datastore.AllocateSpace Datastore.Audit SDN.Use SDN.Audit Pool.Audit`.
- **Templates to clone**, for example in a separate pool with `PVETemplateUser` for the tenant. They need a cloud-init drive and a `ciuser`; with the QEMU guest agent installed and enabled, Lodger knows when a machine has booted.
- **Addresses:** an SDN subnet with a DHCP range. Proxmox's IPAM then knows each machine's address, which Lodger uses when there's no guest agent.
- **Storage that takes snapshots** (qcow2 files, LVM-thin, ZFS, Ceph) for restore points.
- **The server certificate:** if the API uses Proxmox's own certificate, give the tenant `/etc/pve/local/pve-ssl.pem` for `-server-cert`. With a certificate from a trusted authority (such as Let's Encrypt), `-server-cert` isn't needed.

## Tested

Checked on 2026-11-29 and 30 against Proxmox VE 9.3.1 (installed on Debian 13 in a VM), as a user with only the role above on one pool and an API token:

- [x] images, networks and usage without a limit as that user; a template without cloud-init struck through
- [x] creating a machine from a Debian 13 cloud template with the guest agent (running in about a minute), and from one without it (address from the IPAM); ssh into both with the chosen key, hostname set, a custom 10 GB disk grown
- [x] stop, start, and deleting a running machine with its disks
- [x] adding a disk while running (seen in the guest), removing one while running and while stopped, refused while a restore point includes it
- [x] resizing a running machine to 2 CPU and 2 GB (seen in the guest after the restart)
- [x] a restore point while running, restore refused while running and after a disk was added, restored when stopped with the size kept, and deleted
- [x] saving a stopped machine as an image without its data disk, two machines from it with different addresses and host keys, deleting the image; deleting the provider's template refused
