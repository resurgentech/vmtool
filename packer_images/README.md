# packer_images

Packer templates that build qcow2 VM images for vmtool and install them
into a folder or the store. When `config.yml` has `server:`, `just generate`
writes `.images/<template>/password.yml` from the username and password it
passed to packer, then pushes the image to the store
(`vmtool images push --creds .images/<template>`, as `<template>.qcow2`);
if the store does not answer it says so and falls back to the folder.
The `.images/<template>/` directory is already there either way.
Otherwise it copies the image to `$VMTOOL_IMAGE_DIR`
(default `<repo>/images/`); vmtool finds it through `image_dir` in
`config.yml`, so set `image_dir` to the same folder. One template per directory in
`qemu_images/`: `ubuntu2404`, `ubuntu2404_gui`, `ubuntu2404_aws`,
`ubuntu2604`, `ubuntu2604_btrfs`, `ubuntu2604_btrfs_gui`, `ubuntu2604_gui`,
`arch`, `arch_btrfs`, `arch_gui`, `arch_btrfs_gui`, `omarchy` (`just templates` lists them).

```bash
just generate ubuntu2604        # build + copy to image_dir (needs KVM, ~3 GB ISO download; no sudo)
just update ubuntu2604 [host]   # smoke-boot a throwaway clone <host>/ubuntu2604-update (host defaults to this machine)
just validate ubuntu2604        # offline packer validate, no build
just check                      # shape checks + validate every template
```

The `arch*` images are snapshots of a rolling release: on one more than a few
days old run a full `pacman -Syu` (and reboot) before installing anything,
never `pacman -Sy <package>`, and rebuild monthly ([CLAUDE.md](CLAUDE.md),
"Arch").

`omarchy` is an installed Omarchy with its desktop. How to use it, update it and
bump it, and what is public about its passwords: [OMARCHY.md](OMARCHY.md).

See [CLAUDE.md](CLAUDE.md) for the pipeline, layout and variables.
