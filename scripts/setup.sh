#!/usr/bin/env bash
set -euo pipefail

# rpm-ostree turns each package's directories on /var into tmpfiles entries. postgresql-dirs.conf
# creates /var/lib/pgsql, and pgdata.conf's data directory uses no other.
rm /usr/lib/rpm-ostree/tmpfiles.d/postgresql19-server.conf
# PGDG's RPM gives postgres a login shell. rpm-ostree keeps the users that packages create in
# /usr/lib/passwd, which usermod does not edit.
sed -i '/^postgres:/s,:[^:]*$,:/usr/sbin/nologin,' /usr/lib/passwd
# systemd-getty-generator adds a login prompt on the kernel's serial console.
# Masking the template drops it, and the console output stays readable.
systemctl mask serial-getty@.service
# NetworkManager-dispatcher runs its scripts as root on network changes, and the VM needs none of them.
# Nothing logs in, so systemd-homed has no home directory to manage.
systemctl mask NetworkManager-dispatcher.service getty@.service systemd-homed.service systemd-homed-activate.service
# systemd-oomd acts only on units that set ManagedOOM* settings, and no unit in the image sets one,
# so it would run with nothing to watch.
systemctl mask systemd-oomd.service systemd-oomd.socket
# authselect rewrites the PAM and NSS files in /etc on every boot.
# Nothing reads systemd-report's metrics, and bootc alone updates the VM.
systemctl mask authselect-apply-changes.service systemd-report.socket systemd-report-basic.socket systemd-report-cgroup.socket systemd-report-files.socket systemd-report-sign-plain.socket systemd-report-sign-tpm2.socket systemd-report-sign-tsm.socket systemd-journalctl-metrics.socket systemd-sysupdate-notify-bootctl.socket systemd-sysupdate-notify-pcrlock.socket systemd-sysupdate-notify-sysext.socket
# A TPM clear would destroy the key that /var's LUKS2 volume is sealed under.
systemctl mask systemd-tpm2-clear.service
# systemd-sysext and systemd-confext merge extensions from /var/lib/extensions and /var/lib/confexts
# over /usr and /etc before sysinit.target. The image contains none, and the encrypted partition at
# /var lies outside the composefs digest.
systemctl mask systemd-sysext.service systemd-confext.service
# Each opens a root shell on the console, and nothing logs in to use one.
systemctl mask emergency.service rescue.service

semodule -n -i /usr/share/selinux/packages/bootc-sealed-vm/*.pp
# COPY'd binaries and the paths the modules label need SELinux labels.
restorecon -R /usr/bin /usr/libexec/caddy /usr/pgsql-19 /etc/caddy /etc/stalwart

groupadd -r caddy
useradd -r -g caddy -d /var/lib/caddy -s /usr/sbin/nologin caddy
groupadd -r stalwart
useradd -r -g stalwart -d /var/lib/stalwart -s /usr/sbin/nologin stalwart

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

# Every unit this repository provides links the shared restrictions, and so do chronyd and nftables.
for unit in boot-configuration modules-disabled enable-phc wireguard wireguard-sync wireguard-peer-traffic boot-postgresql caddy postgresql stalwart-apply stalwart chronyd nftables; do
    mkdir -p /usr/lib/systemd/system/$unit.service.d
    ln -s ../../service-restrictions.conf /usr/lib/systemd/system/$unit.service.d/service-restrictions.conf
    ln -s ../../service-isolation.conf /usr/lib/systemd/system/$unit.service.d/service-isolation.conf
done
for unit in stalwart-apply stalwart; do
    ln -s ../../run-as-stalwart.conf /usr/lib/systemd/system/$unit.service.d/run-as-stalwart.conf
done
for unit in boot-postgresql postgresql; do
    ln -s ../../pgdata.conf /usr/lib/systemd/system/$unit.service.d/pgdata.conf
done

# 90-ptp-ena.rules starts chronyd.
systemctl disable chronyd
systemctl enable nftables enable-phc wireguard wireguard-sync.timer wireguard-peer-traffic caddy.socket caddy postgresql stalwart modules-disabled bootc-fetch-apply-updates.timer

bootc container lint
