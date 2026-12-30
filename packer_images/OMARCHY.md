# The `omarchy` image

An installed Omarchy as a vmtool image: UEFI, an encrypted btrfs root that
unlocks by itself, and the Omarchy desktop logged in as `omarchy`. It is built
by `qemu_images/omarchy` and used like any other image:

```bash
just generate omarchy                                      # build, push to the store
vmtool create hv1/om1 omarchy.qcow2 --pool nvme-thin \
  --memory 4 --vcpus 4 --playbook rotate_bot.yml
vmtool screenshot hv1/om1 om1.ppm
```

## What to know when you use it

- **The encryption protects nothing.** The disk passphrase and the `omarchy`
  user's password are both `omarchy`, published by Omarchy, and the key that
  unlocks the disk at boot is the same in every copy. For a disk that has to be
  secret, install from the ISO (below).
- **Two users.** `bot` is for ssh and vmtool, with sudo. `omarchy` owns the
  desktop: it is logged in at every boot, and its home and settings are
  Omarchy's. To act on the desktop from a script, run as it:
  `sudo -iu omarchy ...`.
- **Run `rotate_bot.yml` or `setup_bot.yml` at create.** Until then sshd takes
  passwords, and both logins on the image are public ones.
- **Give it 4 GiB or more, and 40 GB of disk** (the image's own size).
- **Update with `omarchy update`, not pacman.** Run it as `omarchy`:
  `sudo -iu omarchy omarchy update -y`. It asks sudo for a password; in a
  script, give `omarchy` a sudoers drop-in for the run and remove it after, as
  the template does. Omarchy refuses a direct `pacman -Syu` that has something to
  upgrade, so `vm_upgrade.yml` does not work here. `pacman -S <package>` does.
  Reboot when the update brought a kernel.
- **Growing the disk.** `--disk-size` at create is complete at the first boot.
  `vmtool resize-disk` on a running clone grows the partition, then fails with
  "reboot the VM": growing the encrypted mapping would need the passphrase.
  Reboot, and the disk is full size. A create whose grow fails still runs its
  playbook and then exits with an error. A vmtool built before
  2026-12-30 skipped the playbook: run it by hand with
  `vmtool playbook HOST/VM rotate_bot.yml`.
- **The power button does nothing.** Omarchy ignores it; `vmtool reboot` goes
  through the guest agent and works.
- NetworkManager runs the network, not systemd-networkd or netplan. The firewall
  (ufw) is on and lets ssh in.

## How it is built

The source is the disk image Omarchy publishes for testing, not the ISO: it is
already installed and already unlocks itself. The template:

1. boots it, and removes the one sshd file that allows keys only. That is done
   from outside, with a systemd credential in the VM's SMBIOS tables
   (`tmpfiles.extra`), so packer can log in with the published password;
2. runs `omarchy update -y`, installs cloud-init, the guest agent and the rest,
   and makes the `packer` login;
3. reboots once, with nobody typing;
4. adds one throwaway LUKS key slot (7) and writes its key to
   `/cc_growpart_keydata`. That is cloud-init's own mechanism: at a clone's first
   boot it grows the partition, the mapping and the filesystem, then deletes the
   slot and the file. The published slots, 0 and 1, are not touched;
5. runs `files/omarchy-reseal.sh`, which does again what Omarchy's own
   `vm-seal` did to the published image: no machine id, host keys, network
   leases, seeds, journal or snapshots are left.

## A newer version

Do this monthly, or for a new release:

1. `curl -fsS https://nightly.omarchy.org/stable/latest.json` and take `vm.url` and
   `vm.sha256`;
2. set `iso_url` and `iso_checksum` in `qemu_images/omarchy/template.pkr.hcl`;
3. `just check`, then `just generate omarchy`;
4. clone it and test: login, two reboots, `--disk-size 60`, and look at a
   screenshot. The desktop has to be there, not a passphrase prompt.

A rebuild without a new pin also gives current packages. How long Omarchy keeps
an old version on that server is not known, so the copy to rely on is the built
image in the store.

If packer cannot log in on a new version, the sshd file was renamed or the
password changed: see Omarchy's
[`docs/vm-images.md`](https://github.com/omacom/omarchy-iso/blob/main/docs/vm-images.md),
which also has the documented way in, an ssh key in the same kind of credential.

## By hand, from the ISO

**Not tried here.** This is put together from Omarchy's
[`docs/autoinstall.md`](https://github.com/omacom/omarchy-iso/blob/main/docs/autoinstall.md)
and the source of its installer. Use it if the published image goes away, or for
a machine with a passphrase of its own. vmtool cannot attach a second drive with
the answers, so this runs on plain QEMU or libvirt; the result is a qcow2 that
`vmtool images push` takes.

**1. The answers.** The ISO installs without a keyboard when it finds a drive
labelled `cidata`. **That drive holds the disk passphrase in clear text: keep it
out of git, and delete it afterwards.** It has three files:

- `user_configuration.json`: disk, hostname, keyboard, time zone, packages. Its
  contents change between versions, so do not write it from memory: run the ISO
  once by hand, answer its questions, and copy the file it writes to `/root`.
- `user_credentials.json`:

  ```json
  {
      "encryption_password": "<DISK PASSPHRASE>",
      "root_enc_password": "<HASH>",
      "users": [
          { "username": "<USER>", "enc_password": "<HASH>", "groups": [], "sudo": true }
      ]
  }
  ```

  `<HASH>` is the output of `openssl passwd -6`.
- `authorized_keys`: your public ssh key. With it the installer turns on sshd and
  opens port 22; without it there is no way in but the screen.

```bash
genisoimage -output cidata.iso -volid cidata -joliet -rock cidata/
```

**2. The install.** UEFI without Secure Boot, 4 GiB, an empty 40 GB disk, the
ISO and `cidata.iso` as CDs, and the disk first in the boot order:

```bash
qemu-img create -f qcow2 omarchy.qcow2 40G
cp /usr/share/edk2/x64/OVMF_VARS.4m.fd vars.fd
qemu-system-x86_64 -enable-kvm -cpu host -machine q35 -smp 4 -m 4G \
  -drive if=pflash,format=raw,readonly=on,file=/usr/share/edk2/x64/OVMF_CODE.4m.fd \
  -drive if=pflash,format=raw,file=vars.fd \
  -drive file=omarchy.qcow2,if=none,id=disk,discard=unmap \
  -device virtio-blk-pci,drive=disk,bootindex=1 \
  -drive file=omarchy.iso,media=cdrom,if=none,id=iso \
  -device ide-cd,drive=iso,bootindex=2 \
  -drive file=cidata.iso,media=cdrom \
  -device virtio-vga -qmp unix:qmp.sock,server,nowait \
  -nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:2222-:22
```

It installs and reboots by itself.

**3. The first boot stops at the passphrase.** A person types it in the window
(or a VNC viewer, or `virt-viewer` for libvirt). An agent sends the keys through
QEMU's control socket, one `send-key` for each character and then `ret`:

```json
{"execute": "qmp_capabilities"}
{"execute": "send-key", "arguments": {"keys": [{"type": "qcode", "data": "o"}]}}
```

libvirt has the same as `virsh send-key <domain> KEY_O`. The splash screen drops
keys that come too early, so Omarchy's `vm-seal` sends the passphrase again
every 16 seconds until ssh answers.

**4. Nobody at later boots.** Once logged in, run
`omarchy-setup-security-passwordless-login always`, or Setup > Security in the
menu, and reboot to see that nothing asks. The disk key is then on the disk
itself, so anyone who has the disk can open it.

**5. For vmtool**, the VM still needs what the template adds: cloud-init, the
guest agent, a login, and the reseal. "What a template must be" in the
[README](../README.md) has the list.
