#!/bin/bash
# Seals an Omarchy build VM again, so that every clone's next boot is a first
# boot of its own. Run as root, last, by qemu_images/omarchy.
#
# The published image is sealed by Omarchy's own test/vm-image/vm-seal
# (https://github.com/omacom/omarchy-iso); building on it uses that up. The
# identity steps here are that script's, by its authors. The snapshots, the
# loader's random seed and the cloud-init lines are ours.
set -euo pipefail
trap 'echo "omarchy-reseal: failed at: $BASH_COMMAND" >&2' ERR

# The snapshots the update made, and their boot entries. @factory is not one.
snapper --csvout --no-headers list --columns number | grep -vx 0 | while read -r n; do
	snapper delete --sync "$n"
done
omarchy-boot-sync sync
[[ $(snapper --csvout --no-headers list --columns number) == 0 ]]

mid=$(cat /etc/machine-id)
[[ $mid =~ ^[0-9a-f]{32}$ ]]
# Limine's entry names the machine it belongs to, and Omarchy's tools skip an
# entry of another machine. systemd-boot needs nothing: a clone's next boot
# image is named for the clone and becomes the default.
if [[ -f /boot/limine.conf ]]; then sed -i "s/machine-id=$mid *//" /boot/limine.conf; fi

rm -f /var/lib/dbus/machine-id /etc/ssh/ssh_host_*
mapfile -t homes < <(awk -F: '$3 >= 1000 && $3 < 60000 { print $6 }' /etc/passwd)
(( ${#homes[@]} >= 2 )) # omarchy and the packer login
for h in /root "${homes[@]}"; do rm -f "$h/.ssh/authorized_keys" "$h/.bash_history"; done

# The installer's factory snapshot carries a machine ID too.
top=$(mktemp -d)
mount -o subvolid=5 "$(findmnt -no SOURCE / | sed 's/\[.*//')" "$top"
if [[ -s $top/@factory/etc/machine-id ]]; then
	ro=$(btrfs property get -ts "$top/@factory" ro)
	btrfs property set -ts "$top/@factory" ro false
	: >"$top/@factory/etc/machine-id"
	btrfs property set -ts "$top/@factory" ro "${ro#ro=}"
fi
umount "$top"
rmdir "$top"

# Stopping the unit saves a seed; with it stopped, shutdown saves none.
systemctl stop systemd-random-seed.service
rm -f /var/lib/systemd/random-seed /var/lib/systemd/credential.secret /boot/loader/random-seed

# Leases, and the key NetworkManager derives stable addresses from.
systemctl stop NetworkManager.service
rm -f /var/lib/NetworkManager/*.lease /var/lib/NetworkManager/secret_key \
	/var/lib/NetworkManager/seen-bssids /var/lib/NetworkManager/timestamps \
	/var/lib/NetworkManager/NetworkManager.state

find /var/cache/pacman/pkg -mindepth 1 -delete
sed -i '/^127[.]0[.]1[.]1[[:space:]]/d' /etc/hosts

# Send journald to /run, so shutdown writes nothing back to the disk.
journalctl --relinquish-var
rm -rf /var/log/journal/*

left=$(find /etc/ssh/ssh_host_* /var/lib/NetworkManager/*.lease /var/log/journal/* \
	"${homes[@]/%//.ssh/authorized_keys}" /var/lib/systemd/random-seed 2>/dev/null || true)
[[ -z $left ]]

# Hand freed blocks back to the disk image.
sync
fstrim -av

# Empty, not "uninitialized": that string is a first boot to systemd, which then
# applies Arch's presets and turns units off. Empty takes the VM's own id.
cloud-init clean --logs
: >/etc/machine-id
