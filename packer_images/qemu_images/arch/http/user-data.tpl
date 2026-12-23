#cloud-config
# Read by the live ISO's cloud-init, only to make the login packer connects
# with. The installed system boots with the same CD, so nothing else goes here.
users:
  - name: ${PKR_VAR_username}
    passwd: "${PKR_VAR_hashedpassword}"
    lock_passwd: false
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
ssh_pwauth: true
