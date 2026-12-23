packer {
  required_plugins {
    qemu = {
      version = ">= 1.0.0"
      source  = "github.com/hashicorp/qemu"
    }
    ansible = {
      version = ">= 1.1.0"
      source  = "github.com/hashicorp/ansible"
    }
  }
}

source "qemu" "arch" {
  # Pinned by date and sum. archive.archlinux.org keeps old ISOs; the mirrors
  # keep about three. To bump: CLAUDE.md, "Arch".
  iso_url          = "https://archive.archlinux.org/iso/2026.12.01/archlinux-2026.12.01-x86_64.iso"
  iso_checksum     = "sha256:f8afaefe7db7f33017f6b510526f565867b4482977c68e8b2d3b6471f274f468"
  output_directory = var.output_directory
  vm_name          = var.distro
  format           = "qcow2"
  disk_size        = "20G"
  memory           = 4096
  cpus             = 4
  accelerator      = "kvm"
  machine_type     = "q35"
  net_device       = "virtio-net-pci"
  disk_interface   = "virtio"
  headless         = true
  boot_wait        = "10s"

  # UEFI: OVMF without secure boot (paths are Arch edk2-ovmf; see variables).
  efi_boot          = true
  efi_firmware_code = var.efi_firmware_code
  efi_firmware_vars = var.efi_firmware_vars

  # The live ISO runs cloud-init, which reads this CD and makes the login
  # packer connects with. No boot command is typed.
  cd_files = ["./http/user-data", "./http/meta-data"]
  cd_label = "cidata"

  shutdown_command = "echo '${var.password}' | sudo -S shutdown -P now"
  ssh_username     = var.username
  ssh_password     = var.password
  ssh_timeout      = "60m"
}

build {
  sources = ["source.qemu.arch"]

  # --- on the live ISO ---------------------------------------------------
  provisioner "file" {
    source      = "${path.root}/../../files/99-wildcard.network"
    destination = "/tmp/99-wildcard.network"
  }

  # Shared by every arch* template; ROOT_FS is all that differs.
  provisioner "shell" {
    script = "${path.root}/../../files/arch-install.sh"
    environment_vars = [
      "ROOT_FS=btrfs",
      "USERNAME=${var.username}",
      "PASSWORD=${var.password}",
      "TARGET_HOSTNAME=${var.distro}",
    ]
    execute_command = "sudo env {{ .Vars }} bash {{ .Path }}"
  }

  provisioner "shell" {
    inline            = ["sudo systemctl reboot"]
    expect_disconnect = true
  }

  # --- on the installed system -------------------------------------------
  provisioner "shell" {
    pause_before = "30s"
    inline = [
      "if [ -e /run/archiso ]; then echo 'still on the live ISO: the installed system did not boot' >&2; exit 1; fi",
    ]
  }

  # cloud-init config shared by every template. See files/99-vmtool.cfg.
  provisioner "file" {
    source      = "${path.root}/../../files/99-vmtool.cfg"
    destination = "/tmp/99-vmtool.cfg"
  }

  # tmpfiles rule shared by every template. See CLAUDE.md "/tmp on disk".
  provisioner "file" {
    source      = "${path.root}/../../files/00-vmtool-tmp.conf"
    destination = "/tmp/00-vmtool-tmp.conf"
  }

  provisioner "file" {
    source      = "${path.root}/../../files/pacman-init.service"
    destination = "/tmp/pacman-init.service"
  }

  # cloud-init is enabled only here, so it has not run on this system: it
  # never acted on the CD, and the clone's first boot is its first.
  provisioner "shell" {
    inline = [
      "sudo install -m 0644 /tmp/99-vmtool.cfg /etc/cloud/cloud.cfg.d/99-vmtool.cfg",
      "sudo install -m 0644 /tmp/00-vmtool-tmp.conf /etc/tmpfiles.d/00-vmtool-tmp.conf",
      "sudo install -m 0644 /tmp/pacman-init.service /etc/systemd/system/pacman-init.service",
      "sudo mkdir -p /etc/systemd/system/systemd-networkd-wait-online.service.d",
      "printf '[Service]\\nExecStart=\\nExecStart=/usr/lib/systemd/systemd-networkd-wait-online --any\\n' | sudo tee /etc/systemd/system/systemd-networkd-wait-online.service.d/10-any.conf",
      "sudo systemctl enable cloud-init-local.service cloud-init-main.service cloud-init-network.service cloud-config.service cloud-final.service pacman-init.service",
    ]
  }

  # use_proxy = false: talk to the qemu port-forward directly; packer's SSH
  # proxy breaks scp/sftp with current OpenSSH. Password auth needs sshpass.
  provisioner "ansible" {
    playbook_file = "${path.root}/../../../ansible/playbooks/install_gui_arch.yml"
    user          = var.username
    use_proxy     = false
    extra_arguments = [
      "--extra-vars", "ansible_password=${var.password}",
      "--scp-extra-args", "'-O'",
    ]
  }

  # The reset: the same commands as ansible/playbooks/image_reset_arch.yml.
  # This is the LAST provisioner, and emptying machine-id its last line: an
  # empty file takes the VM's own id at the next boot, and "uninitialized"
  # (cloud-init clean --machine-id) would make systemd apply Arch's presets,
  # which turn units off.
  provisioner "shell" {
    inline = [
      "sudo timeout 60 cloud-init status --wait || true",
      "sudo grub-mkconfig -o /boot/grub/grub.cfg",
      "if ! sudo test -e /boot/efi/EFI/BOOT/BOOTX64.EFI; then sudo grub-install --target=x86_64-efi --efi-directory=/boot/efi --removable --no-nvram; fi",
      # No --now: stopping it would unmount /tmp under this provisioner.
      "sudo systemctl mask tmp.mount",
      "sudo find /var/cache/pacman/pkg -mindepth 1 -delete",
      # pacman-init.service makes a new keyring at the clone's first boot.
      "sudo rm -rf /etc/pacman.d/gnupg",
      "sudo rm -f /root/.bash_history",
      "sudo sed -i '/^127[.]0[.]1[.]1[[:space:]]/d' /etc/hosts",
      "sudo cloud-init clean --logs",
      "sudo truncate -s 0 /etc/machine-id",
    ]
  }
}

variable "efi_firmware_code" {
  description = "OVMF firmware code file (non-secure-boot). Default is Arch's edk2-ovmf; other distros use different paths."
  type        = string
  default     = "/usr/share/edk2/x64/OVMF_CODE.4m.fd"
}

variable "efi_firmware_vars" {
  description = "OVMF NVRAM template (non-secure-boot). Default is Arch's edk2-ovmf; other distros use different paths."
  type        = string
  default     = "/usr/share/edk2/x64/OVMF_VARS.4m.fd"
}

variable "output_directory" {
  description = "The directory where the output files will be stored."
  type        = string
}

variable "distro" {
  description = "Name of the VM distro, usually short name like arch."
  type        = string
}

variable "username" {
  description = "Initial username for the VM."
  type        = string
}

variable "password" {
  description = "Password for the initial user."
  type        = string
}
