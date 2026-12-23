#!/bin/bash
# Installs Arch Linux on /dev/vda from the live ISO, for the arch* templates.
# Run as root by packer (a shell provisioner), over ssh to the live system:
#
#   ROOT_FS=ext4|btrfs USERNAME=... PASSWORD=... TARGET_HOSTNAME=... arch-install.sh
#
# It wants 99-wildcard.network beside it in /tmp (packer uploads it first).
# The caller reboots; the rest of the image is made on the installed system.
set -euo pipefail

die() { echo "arch-install: $*" >&2; exit 1; }

# It wipes a disk, so it runs nowhere but on the live ISO.
[[ -d /run/archiso ]] || die "not the Arch live ISO (/run/archiso is missing)"
[[ $EUID -eq 0 ]] || die "run as root"

ROOT_FS="${ROOT_FS:?ext4 or btrfs}"
USERNAME="${USERNAME:?the login to make}"
PASSWORD="${PASSWORD:?its password}"
TARGET_HOSTNAME="${TARGET_HOSTNAME:?the build VM name}"
DISK=/dev/vda
NETWORK=/tmp/99-wildcard.network
[[ -b $DISK ]] || die "no $DISK"
[[ -f $NETWORK ]] || die "no $NETWORK"

# The live system makes its own pacman keyring in the background.
for _ in $(seq 60); do
    systemctl is-active --quiet pacman-init.service && break
    sleep 2
done
systemctl is-active --quiet pacman-init.service || die "the live system's pacman keyring is not ready"

# One fixed mirror, which redirects to a near one. reflector would replace the
# list with whichever mirrors answered fastest at build time.
systemctl stop reflector.service || true
echo 'Server = https://geo.mirror.pkgbuild.com/$repo/os/$arch' > /etc/pacman.d/mirrorlist

# The ISO is weeks older than the packages: refresh the keys that sign them.
pacman -Sy --noconfirm --needed archlinux-keyring

# p1: a 512M EFI system partition at /boot/efi. p2: root, the last partition,
# so vmtool and cloud-init can grow it. No swap.
sfdisk --wipe always --wipe-partitions always "$DISK" <<'EOF'
label: gpt
size=512M, type=uefi
type=linux
EOF
udevadm settle
mkfs.fat -F 32 "${DISK}1"
case "$ROOT_FS" in
    ext4) mkfs.ext4 -F "${DISK}2" ;;
    btrfs) mkfs.btrfs -f "${DISK}2" ;; # flat: root is the top level
    *) die "ROOT_FS is '$ROOT_FS', want ext4 or btrfs" ;;
esac
mount "${DISK}2" /mnt
mount --mkdir "${DISK}1" /mnt/boot/efi

# The kernel package builds an initramfs as it installs, and that wants this.
mkdir -p /mnt/etc
echo 'KEYMAP=us' > /mnt/etc/vconsole.conf

packages=(
    base linux grub efibootmgr dosfstools e2fsprogs btrfs-progs
    openssh sudo python cloud-init cloud-guest-utils qemu-guest-agent
    tmux rsync curl wget git vim less man-db
)
pacstrap -K /mnt "${packages[@]}"
install -m 0644 /etc/pacman.d/mirrorlist /mnt/etc/pacman.d/mirrorlist
genfstab -U /mnt >> /mnt/etc/fstab

# autodetect keeps only the build VM's drivers in the initramfs. A clone runs
# on other virtual hardware, so take them all.
sed -i '/^HOOKS=/s/ autodetect / /' /mnt/etc/mkinitcpio.conf
! grep -q '^HOOKS=.*autodetect' /mnt/etc/mkinitcpio.conf || die "autodetect is still in HOOKS"
arch-chroot /mnt mkinitcpio -P

ln -sf /usr/share/zoneinfo/UTC /mnt/etc/localtime
sed -i 's/^#en_US.UTF-8 UTF-8/en_US.UTF-8 UTF-8/' /mnt/etc/locale.gen
arch-chroot /mnt locale-gen
echo 'LANG=en_US.UTF-8' > /mnt/etc/locale.conf
echo "$TARGET_HOSTNAME" > /mnt/etc/hostname

arch-chroot /mnt useradd -m -G wheel -s /bin/bash "$USERNAME"
echo "$USERNAME:$PASSWORD" | arch-chroot /mnt chpasswd
echo "$USERNAME ALL=(ALL) NOPASSWD:ALL" > "/mnt/etc/sudoers.d/$USERNAME"
chmod 0440 "/mnt/etc/sudoers.d/$USERNAME"

# The network is this one file. cloud-init's network layer is off from the
# first boot, or it would write a file naming the build VM's card.
install -m 0644 "$NETWORK" /mnt/etc/systemd/network/99-wildcard.network
echo 'network: {config: disabled}' > /mnt/etc/cloud/cloud.cfg.d/99-disable-network-config.cfg
ln -sf ../run/systemd/resolve/stub-resolv.conf /mnt/etc/resolv.conf
arch-chroot /mnt systemctl enable systemd-networkd.service systemd-resolved.service sshd.service

# Twice: a boot entry for the build VM's own reboot, and the removable path,
# the only one a clone (which starts with empty NVRAM) can boot.
arch-chroot /mnt grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=arch
arch-chroot /mnt grub-install --target=x86_64-efi --efi-directory=/boot/efi --removable --no-nvram
arch-chroot /mnt grub-mkconfig -o /boot/grub/grub.cfg

sync
umount -R /mnt
echo "arch-install: done ($ROOT_FS)"
