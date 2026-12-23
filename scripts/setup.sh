#!/usr/bin/env bash
set -euo pipefail

semodule -n -i /usr/share/selinux/packages/bootc-sealed-vm/*.pp
# COPY'd binaries and the paths the modules label need SELinux labels.
restorecon -R /usr/bin /usr/libexec
# Without this label the init stays in the kernel's domain, and its first step that executes it again fails.
matchpathcon -n /usr/libexec/confined/init | grep -q ':init_exec_t:'

# The IDs are caddy's in /etc/confined.json and nftables.conf.
groupadd -r -g 2001 caddy
useradd -r -u 2001 -g caddy -d /var/lib/caddy -s /usr/sbin/nologin caddy

# bootc's dracut module embeds setup-root-conf.toml in the initramfs, which applies it before the root mounts.
kernel_version=$(basename /usr/lib/modules/*)
dracut --force --kver "$kernel_version" /usr/lib/modules/"$kernel_version"/initramfs.img
# sulogin opens a shell without a password when the initramfs's root entry has an empty password field.
lsinitrd -f etc/passwd /usr/lib/modules/"$kernel_version"/initramfs.img | grep '^root:[*!]:'
# The UKI embeds the kernel and initramfs, so they move from /usr/lib/modules to /kernel, where
# seal.sh's build_uki reads them.
bootc container split-kernel-and-rootfs --rootfs / --output /kernel

# A umask-002 checkout makes COPY'd files group-writable.
find /usr /etc /opt \( -type f -o -type d \) -perm /022 -exec chmod go-w {} +
# Nothing logs in, so no program that switches users or raises privileges has a caller.
rm -f /usr/bin/su /usr/bin/chsh /usr/bin/chfn /usr/bin/pkexec /usr/bin/sudo
# No program the VM runs needs the set-uid or set-gid bit, so no file keeps either. The build log lists them.
find /usr /etc /opt -type f -perm /6000 -print -exec chmod ug-s {} +
# A file capability puts a program in secure-execution mode and privileges it without either bit.
getcap -r /usr /etc /opt | tee /dev/stderr | cut -d' ' -f1 | xargs -r -n1 setcap -r

chown root:caddy /etc/caddy/Caddyfile
chmod 0640 /etc/caddy/Caddyfile

bootc container lint
