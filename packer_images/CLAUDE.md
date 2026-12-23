# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Packer-based QEMU/KVM VM image builder. Builds qcow2 images and installs them into libvirt. One template per directory under `qemu_images/`:

| Template | Source | Notes |
|----------|--------|-------|
| `ubuntu2404` | 24.04 live-server ISO, subiquity autoinstall | 10G disk; default template |
| `ubuntu2404_gui` | 24.04 live-server ISO | 20G disk; ansible runs `../ansible/playbooks/install_gui.yml` (GNOME, gdm3 autologin, chromium) |
| `ubuntu2404_aws` | 24.04 (noble) cloud image, cloud-init via `cd_files` | 10G disk; rolling image URL (`noble/current/`), checksum read from `noble/current/SHA256SUMS` (see below) |
| `ubuntu2604` | 26.04.1 live-server ISO, subiquity autoinstall | 10G disk |
| `ubuntu2604_btrfs` | 26.04.1 live-server ISO, explicit `storage: config:` | 10G disk; ESP on partition 1, flat btrfs root on partition 2, no swap file |
| `ubuntu2604_btrfs_gui` | 26.04.1 live-server ISO, explicit `storage: config:` | 20G disk; `ubuntu2604_btrfs` storage (ESP p1, btrfs root p2) plus the `install_gui.yml` playbook |
| `ubuntu2604_gui` | 26.04.1 live-server ISO | 20G disk; same shared `install_gui.yml` playbook |
| `arch` | Arch ISO 2026.12.01, `files/arch-install.sh` | 10G disk; ESP on partition 1, ext4 root on partition 2, no swap |
| `arch_btrfs` | same ISO and script (`ROOT_FS=btrfs`) | 10G disk; as `arch` with a flat btrfs root |
| `arch_gui` | as `arch` | 20G disk; plus the `install_gui_arch.yml` playbook (GNOME, GDM autologin, chromium) |
| `arch_btrfs_gui` | as `arch_btrfs` | 20G disk; plus the same playbook |
| `omarchy` | Omarchy's published VM image 4.6.2 | 40G disk; encrypted btrfs root that unlocks itself, the Omarchy desktop; see [OMARCHY.md](OMARCHY.md) |

`just templates` lists them.

**Checksums.** The ISO templates pin a point-release ISO with a `sha256:` sum. `ubuntu2404_aws` downloads the rolling `https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img`, which Canonical republishes in place, so a pinned sum goes stale (it did on 2026-11-16). Its `iso_checksum` is `file:https://cloud-images.ubuntu.com/noble/current/SHA256SUMS`: packer fetches Canonical's sums file and takes the line for the downloaded file's name. Each build gets the newest image, still verified (over HTTPS; the `SHA256SUMS.gpg` signature is not checked). `just check` (`check_rolling_url_checksum`) fails any template whose `iso_url` contains `/current/` or `/latest/` and whose `iso_checksum` does not start with `file:`; any other URL may pin any sum.

## UEFI

All templates build **UEFI** images (see `UEFI.md` for the record and open checks):

- Every `source "qemu"` sets `efi_boot = true`, `efi_firmware_code`, `efi_firmware_vars` (variables defaulting to Arch's non-secure-boot `edk2-ovmf` files `/usr/share/edk2/x64/OVMF_CODE.4m.fd` / `OVMF_VARS.4m.fd`; override with `PKR_VAR_efi_firmware_code` / `PKR_VAR_efi_firmware_vars` on other distros). `edk2-ovmf` must be installed on the build host. Secure boot stays off.
- `boot_wait = "10s"`: OVMF reaches GRUB later than SeaBIOS. `boot_command` is unchanged.
- ISO templates with `layout: direct` get an EFI system partition as p1 and root on p2. The btrfs templates declare the ESP explicitly (512M, fat32, `/boot/efi`, `grub_device`) as p1, btrfs root as p2.
- The **last** provisioner of every template is a shell provisioner that installs the fallback loader `EFI/BOOT/BOOTX64.EFI` (`grub-install --removable --no-nvram`) if missing. Clones start with fresh NVRAM, so only that path boots them. Later steps add their lines to this same provisioner.
- `just check` fails a template lacking `efi_boot = true`, or whose last provisioner is not a shell provisioner containing the BOOTX64.EFI guard and the `grub-install` fallback line. New shape checks are small `check_*` functions in the `check` recipe.
- Old BIOS images keep their names; a rebuild replaces them. There are no `_uefi` templates.

## Clean first boot (cloud-init)

Every image ends clean for cloud-init, so each clone takes its identity at first boot.

- **Why.** Clones of one image used to share the image's machine-id, hence the same DHCP client id (so the same lease and IP), the same SSH host keys and the same hostname. Ubuntu's installer also leaves cloud-init disabled (`/etc/cloud/cloud-init.disabled`, `99-installer.cfg`), so nothing re-ran at first boot.
- **`files/99-vmtool.cfg`** is installed by every template to `/etc/cloud/cloud.cfg.d/` (a `provisioner "file"` to `/tmp`, then `sudo install` in the network shell provisioner, next to `99-disable-network-config.cfg`). It names the datasource (`[NoCloud, None]`), sets `users: []` (no default `ubuntu` user), `ssh_pwauth: true` (vmtool's first login is the packer password), `preserve_hostname: false`, `manage_etc_hosts: localhost` and grows `/` (`growpart` `mode: auto`, `resize_rootfs: true`). `99-disable-network-config.cfg` and the wildcard netplan (see Network below) stay: cloud-init's network layer is off. The name sorts last on purpose: `cloud.cfg.d` merges in lexical order and the last file wins, and the cloud-init package's `90_dpkg.cfg` (which survives the clean) sets its own `datasource_list`; `90-vmtool.cfg` would sort before it and lose.
- **The network provisioner** also installs `files/00-vmtool-tmp.conf` to `/etc/tmpfiles.d/` (mode 0644), directly after `99-vmtool.cfg` (see "/tmp on disk" below).
- **The last provisioner** runs, with sudo and in this order: `cloud-init status --wait || true`; strip `autoinstall` and the `ds=nocloud-net;s=...` token from `GRUB_CMDLINE_LINUX_DEFAULT` and `update-grub`; the BOOTX64.EFI guard; `systemctl mask tmp.mount` (see "/tmp on disk"); `apt-get clean`; empty root's shell history; delete every `127.0.1.1` line from `/etc/hosts` (`sed -i '/^127[.]0[.]1[.]1[[:space:]]/d'`); `cloud-init clean --machine-id --logs`. Nothing runs after it but packer's shutdown.
- **Why the `/etc/hosts` delete.** The installer writes `127.0.1.1<TAB><image name>`, and cloud-init's `manage_etc_hosts: localhost` appends its own `127.0.1.1 <vm> <vm>` line when that one is missing; it never replaces or removes another `127.0.1.1` line. Left in, the image name resolves to 127.0.1.1 on every clone (B0 pilot, `docs/LOG.md`). With the line gone, a clone's first boot writes the only one, naming the VM. The localhost and IPv6 lines stay. It runs just before the clean so the fewest sudo calls run after the build VM's own hostname stops resolving from `/etc/hosts`; sudo may then warn `unable to resolve host` on stderr, which does not fail the build. `ubuntu2404_aws` gets the line too; `sed` exits 0 when there is nothing to delete.
- **`ubuntu2404_aws`** is a cloud image: cloud-init runs during the build from the `cidata` CD and is no longer disabled (`touch /etc/cloud/cloud-init.disabled` is gone from the template and `user-data.tpl`). Its grub line has no packer token, so the strip does nothing.
- **At first boot of a clone**, cloud-init reads the SMBIOS serial vmtool sets (`ds=nocloud;h=<name>;i=<uuid>`) and: sets the hostname (and the `127.0.1.1` line of `/etc/hosts`), generates new SSH host keys, takes a machine-id from the domain UUID, and grows the root partition and filesystem.
- **`--noclone`** on a cleaned image boots the image itself: it uses up the image's first boot, so the image takes that VM's name, keys and machine-id. Run `sudo cloud-init clean --machine-id` in the guest before shutting it down to make it fresh again.
- `just check` fails a template whose last provisioner lacks `cloud-init clean --machine-id`, does not end on it, lacks `cloud-init status --wait` before it, lacks the exact `/etc/hosts` `127.0.1.1` delete line or has it after `cloud-init clean`, or any template that does not install `files/99-vmtool.cfg` to `/etc/cloud/cloud.cfg.d/99-vmtool.cfg`, or whose `template.pkr.hcl` or `user-data.tpl` mentions `cloud-init.disabled`. It also fails if `files/99-vmtool.cfg` is missing.

## /tmp on disk

- **Why.** Ubuntu 26.04's systemd mounts `/tmp` as a tmpfs (the vendor unit `/usr/lib/systemd/system/tmp.mount`, `size=50%`, `nr_inodes=1m`). Test runners on 26.04 VMs used up its 1,048,576 inodes and could no longer create files in `/tmp` while the disk was half empty. 24.04 keeps `/tmp` on the root filesystem.
- **The rule, on both releases** (as 24.04 has it): `/tmp` is a directory on the root filesystem (mode 1777), emptied at every boot, and files older than 30 days are removed daily (`systemd-tmpfiles-clean.timer`, 15 min after boot, then every day). `/var/tmp` is left to each release's own rule.
- **How, part 1: `sudo systemctl mask tmp.mount`** in the last provisioner, after the BOOTX64.EFI guard. Masking creates `/etc/systemd/system/tmp.mount -> /dev/null`, which shadows the vendor unit, so nothing can start it, not even as a static dependency of `local-fs.target`. It does not need the unit file to exist and is idempotent (exit 0), so on 24.04 it is a harmless symlink: no `|| true`, no special case, and 24.04's behaviour does not change. **No `--now`:** stopping the unit would unmount the build VM's `/tmp` under the running provisioner, whose script packer uploaded there. Without it the build VM keeps its tmpfs until packer shuts it down, and the image's next boot (each clone's first boot) has none.
- **How, part 2: `files/00-vmtool-tmp.conf`**, one rule `D /tmp 1777 root root 30d`, installed to `/etc/tmpfiles.d/` by the network provisioner. `D` empties the directory at boot (`systemd-tmpfiles --remove`); the age drives the daily clean. 26.04's own `/usr/lib/tmpfiles.d/tmp.conf` says `q /tmp 1777 root root 10d`, which would never empty `/tmp` at boot once it is on disk. tmpfiles.d takes the first line for a path in lexical file order, so the name starts `00-` to sort before `tmp.conf`. On 24.04 it restates the release's rule, so all seven templates stay identical.
- **Expected journal line on 26.04**, once per boot: `/usr/lib/tmpfiles.d/tmp.conf:11: Duplicate line for path "/tmp", ignoring.` The earlier file wins, as intended.
- **Existing VMs are not changed** by the template fix. The remedy, in the VM (26.04; what is in the tmpfs `/tmp` is lost at that reboot, as at any reboot):
  `printf 'D /tmp 1777 root root 30d\n' | sudo tee /etc/tmpfiles.d/00-vmtool-tmp.conf && sudo systemctl mask tmp.mount && sudo reboot`
- `just check` fails if `files/00-vmtool-tmp.conf` is missing or has no uncommented line exactly `D /tmp 1777 root root 30d`, and (`check_tmp_on_disk`) any template that does not take `../../files/00-vmtool-tmp.conf` and install it with `sudo install -m 0644 ... /etc/tmpfiles.d/00-vmtool-tmp.conf`, whose last provisioner lacks the exact line `"sudo systemctl mask tmp.mount",` or has it after `cloud-init clean`, or that contains `mask --now tmp.mount`.

## Network (netplan)

- **`files/99-wildcard.yaml`** is the one netplan file for all seven Ubuntu templates: `all-en` matches `en*`, `dhcp4: true`, `dhcp-identifier: mac`, `dhcp4-overrides: {use-domains: true}` (the guest takes the DHCP search domain, so one-word names resolve). Each template takes it with a `provisioner "file"` (source `${path.root}/../../files/99-wildcard.yaml`) and `sudo install -m 0600` to `/etc/netplan/99-wildcard.yaml` in its network shell provisioner. No template carries its own copy, and no `user-data.tpl` writes a netplan inline.
- **Why the wildcard.** packer attaches the NIC to `pcie.0` (`ens3`), libvirt puts it behind a pcie-root-port (`enp1s0`), so a config naming one interface is dead on the other host.
- **Why `dhcp-identifier: mac`.** networkd's default DHCP client id derives from the machine-id; clones of one image would otherwise ask for the same lease. The MAC differs per clone.
- **`ubuntu2404_aws`** is not given the netplan during the build: cloud-init's own DHCP config keeps the build VM reachable, and the template's first provisioner removes `50-cloud-init.yaml` and installs the wildcard for the clone's first boot.
- `just check` fails if `files/99-wildcard.yaml` is missing or lacks `dhcp-identifier: mac`, if a template dir holds any `*.yaml`/`*.yml`, if a `user-data.tpl` writes a netplan (an uncommented `path: /etc/netplan...` or `ethernets:`), or if a template does not take the shared file or install it with `install -m 0600` to `/etc/netplan/99-wildcard.yaml`.

## Arch (`arch*`)

The UEFI, clean-first-boot, /tmp and network sections above give the reasons in full, for Ubuntu. This is what the Arch templates do instead. vmtool uses the images the same way: the `packer` login, `rotate_bot.yml` at create, `--disk-size`, reboot.

**The install route.** Nothing is typed. The official ISO's live system runs cloud-init and sshd by itself, and cloud-init reads a CD labelled `cidata` that packer makes from `http/user-data` and `http/meta-data` (`cd_files`, `cd_label`). That user-data only makes the `packer` login. Packer then:

1. logs in to the live system and runs `files/arch-install.sh` with `ROOT_FS=ext4` or `btrfs` (all that differs between the two). It refuses to run where `/run/archiso` is missing, since it wipes `/dev/vda`;
2. reboots, and fails at once if `/run/archiso` still exists (the installed system did not boot);
3. installs the shared files, enables cloud-init, runs the desktop playbook on `*_gui`, and resets the image.

**What differs from Ubuntu, and why.**

- **Rolling.** An image is a snapshot of its build day. There is no `26.04` to stay on.
- **Network.** `files/99-wildcard.network`, one systemd-networkd file with the same meaning as `99-wildcard.yaml` (`en*`, DHCPv4, client id from the MAC, the DHCP search domain). netplan would be an extra package to write that one file. A drop-in makes `systemd-networkd-wait-online` wait for `--any` card.
- **initramfs without `autodetect`.** That hook keeps only the build VM's drivers, and a clone runs on other virtual hardware.
- **pacman's keyring.** `/etc/pacman.d/gnupg` holds a private signing key that clones must not share, so the image ships without it and `files/pacman-init.service` makes one at the clone's first boot, before sshd.
- **machine-id.** The last line empties `/etc/machine-id` instead of `cloud-init clean --machine-id`, which writes `uninitialized`. systemd takes that for a first boot and applies the distro's unit presets, and Arch's preset is `disable *`: sshd and cloud-init would be turned off. An empty file still takes the id from the VM's UUID.
- **cloud-init's wait is bounded** (`timeout 60`): cloud-init is only enabled during the build and does not run on the build VM, so `status --wait` would never return. The build log shows it stopped by signal 15; that is expected.
- **`/etc/hosts`.** Arch's cloud-init puts the VM's name on a `127.0.0.1` line, not `127.0.1.1`.
- **One mirror**, `https://geo.mirror.pkgbuild.com`, which redirects to a near one.

**On an image more than a few days old run a full `pacman -Syu` (and reboot) before installing anything; never `pacman -Sy <package>`.** The mirrors keep only the newest version of a package, so installing from old package lists gives 404s, and installing from new lists without upgrading the rest is a partial upgrade, which Arch does not support. `vm_upgrade.yml` does the full upgrade.

**Rebuild routine.** Monthly, or when an install fails on a missing package version:

1. take the newest ISO's version and `sha256` from <https://archlinux.org/releng/releases/json/>;
2. set `iso_url` (the dated URL on `archive.archlinux.org`, which keeps old ISOs; the mirrors keep about three) and `iso_checksum` in all four `arch*` templates;
3. `just check`, then `just generate <template>` for each;
4. clone each image and test it: login, reboot, disk size, and the desktop on `*_gui`.

A rebuild with the same ISO also gives current packages: the script installs from the mirror, not from the ISO.

`just check` (the `check_arch_*` functions) pins all of this: no `boot_command`, the CD, the dated ISO and its sum, the script and its package list, the `/run/archiso` guard after the install, the shared files, the desktop playbook on `*_gui`, and the last provisioner line by line.

## Omarchy (`omarchy*`)

[OMARCHY.md](OMARCHY.md) has the use, the build in five steps, the version bump and the install by hand. For work on the template:

- It starts from a finished disk (`disk_image = true`), so it has no `http/` and no `user-data`; `generate` and `validate` skip that step when a template has no `http/` directory. packer logs in as `omarchy` with the published password and runs every shell provisioner as root (`local.as_root`).
- **The reseal is the last provisioner, and `: >/etc/machine-id` its last line** (empty, for the reason in "Arch"). Anything that writes identity or state goes before it.
- **Never touch LUKS slots 0 and 1.** Slot 1 is the key in the boot image; without it the VM stops at a passphrase prompt. The throwaway slot for growing is 7.
- `omarchy` gets passwordless sudo for `omarchy update` only; the drop-in is removed in the next provisioner.
- There is no reset playbook: a template saved from an Omarchy clone is not resealed.

`just check` (the `check_omarchy_*` functions) pins these: the versioned URL and its sum, UEFI, the sshd file removed, the packages, the shared files, the passwordless sudo taken back, the grow key, and the reseal last.

## Commands

`justfile` is the only entry point (the old `run` script is gone). Recipes take a template dir name (default `ubuntu2404`).

```bash
just generate <template>       # render user-data, packer build, push to the store (server: in config.yml and it answers) else copy to $VMTOOL_IMAGE_DIR (default <repo>/images/); KVM, ISO download, no sudo
just validate <template>       # render user-data, packer init + validate; offline, no build, no sudo
just update <template> [host]  # smoke-boot a throwaway clone <host>/<template>-update of <template>.qcow2 (host defaults to `scripts/cert.sh --local-name`); deletes a leftover one first; no upgrade playbook
just check                     # shape checks (UEFI, clean first boot, netplan, checksums, /tmp on disk, no `run` script, update clones to host/vm) + validate every template (the gate for this directory)
just clean <template>          # delete output for one template
just distclean                 # delete all output
```

`update` runs `vmtool create <host>/<template>-update <template>.qcow2` from the repo root as an ordinary clone (no `--noclone`: that would boot the cached image itself and use up its first boot). The image comes from `image_dir` or the store like any create. The VM is a throwaway smoke boot; the recipe prints how to delete it (`vmtool delete <host>/<template>-update`). `just check` (`check_update_clone`, `check_no_run_script`) fails if `update` stops naming `host/<template>-update` or uses `--noclone`, if a file `run` returns, or if README.md, CLAUDE.md or the justfile name the old script.

`generate` does the full pipeline:
1. `envsubst` renders `http/user-data.tpl` → `http/user-data` (cloud-init autoinstall config)
2. `packer init .` + `packer build .` in `qemu_images/<template>/`
3. Writes `<repo>/.images/<template>/password.yml` from `PKR_VAR_username` and `PKR_VAR_password` (the values passed to packer). No key file. This happens before the push, and the directory stays if the push never runs.
4. If `config.yml` (repo root, the file vmtool reads) has a `server:` key and `<repo>/vmtool` exists, runs `vmtool images push --name <template>.qcow2 --creds .images/<template> output/<template>/<template>` from the repo root. No `--ssh-*` flag. vmtool reads the store token itself (`VMTOOL_SERVER_TOKEN` or `.env`); the recipe never touches it. On success it stops there. If the store does not answer (push says "no store in use": unreachable or no token), it prints `store did not answer; falling back to image_dir` and does step 5. Any other push failure (digest or size mismatch, store error) fails the recipe; the image stays in `output/<template>/`. `.images/<template>/` is already there.
5. Otherwise (no `server:`: it prints `no server: in config.yml; copying to image_dir`; no built `<repo>/vmtool`: it says so) or after that fallback, copies the built qcow2 to `$VMTOOL_IMAGE_DIR/<template>.qcow2` (default `<repo>/images/`, created if missing; no sudo). It copies to a temp name in that folder and `mv`s it into place, so a reader never sees a half file. No `pool-refresh`.

vmtool finds the image through `image_dir` in `config.yml`: set `image_dir` to the same folder (`<repo>/images/` unless you set `VMTOOL_IMAGE_DIR`). `images/` is gitignored. `just check` (`check_generate_store_push`) fails if `generate` stops looking for `server:`, stops running `images push --name <template>.qcow2`, stops passing `--creds .images/<template>`, stops writing `password.yml` from those two variables before the push, passes an `--ssh-*` flag, loses the `falling back to image_dir` line or the image_dir copy, tries the copy before the push, or handles the token. `just check` (`check_generate_image_dir`) fails if `generate` stops copying into `${VMTOOL_IMAGE_DIR:-<repo>/images}`, uses `sudo` or `pool-refresh`, or the repo `.gitignore` lacks `images/`.
## Architecture

```
justfile                         # recipes: generate, validate, check, clean, ...
qemu_images/<template>/          # ubuntu2404*, ubuntu2604*, arch*, omarchy (see table above)
  template.pkr.hcl               # Packer QEMU builder config
  .gitignore                     # ignores http/user-data
  http/                          # not in omarchy
    user-data.tpl                # cloud-init autoinstall template (envsubst vars)
    user-data                    # generated at build/validate time (gitignored; holds a password hash)
    meta-data                    # empty, required by cloud-init
files/                           # shared by every template
  00-vmtool-tmp.conf             # tmpfiles.d rule installed to /etc/tmpfiles.d/ (/tmp emptied at boot, 30d)
  99-vmtool.cfg                  # cloud-init config installed to /etc/cloud/cloud.cfg.d/
  99-wildcard.yaml               # netplan config installed to /etc/netplan/ (mode 0600); ubuntu*
  99-wildcard.network            # the same for systemd-networkd, installed to /etc/systemd/network/; arch*
  arch-install.sh                # installs Arch from the live ISO; arch*
  pacman-init.service            # makes the pacman keyring at a clone's first boot; arch*
  omarchy-reseal.sh              # takes the build VM's identity and state out; omarchy
keys/                            # SSH keys added to authorized_keys (gitignored)
output/                          # packer build output, qcow2 files (gitignored)
```

## Key variables

Set in `justfile`, exported as `PKR_VAR_*` for Packer:

| Var | Default |
|-----|---------|
| `PKR_VAR_distro` | template dir name (`ubuntu2404`) |
| `PKR_VAR_username` | `packer` |
| `PKR_VAR_password` | `packer` |
| `PKR_VAR_hashedpassword` | sha512crypt of password |
| `PKR_VAR_output_directory` | `output/<template>` |

## Adding a new distro

1. Create `qemu_images/<distro>/` mirroring an existing template (e.g. `ubuntu2604`), including its `.gitignore`
2. Update ISO url/checksum in `template.pkr.hcl` (a pinned URL takes `sha256:<hex>`; a rolling `/current/` URL takes `file:<url of its SHA256SUMS>`, which `just check` enforces)
3. Adjust boot commands if distro installer differs
4. `just validate <distro>` and `just check`; a new release of a known family needs no script change, templates are picked up by directory name

A template's family is what its name starts with: `ubuntu*`, `arch*`, `omarchy*`. `just check` runs that family's list of shape checks and fails any other name. A new family needs:

- its own list in the `check` recipe (`<family>_checks` and a line in the `case`). Reuse the checks that hold as they are and write new ones for the rest; do not loosen an existing family's;
- a reset playbook in `../ansible/playbooks/` with the last provisioner's commands, and its name in `resetPlaybookFor` (`../scripts/image_reset_test.go`);
- its names in `setup_bot.yml` and `rotate_bot.yml` (ssh unit, GDM, default group) and its upgrade in `vm_upgrade.yml`.
