#!/usr/bin/env bash
set -euo pipefail

# rpm-ostree turns each package's directories on /var into tmpfiles entries. postgresql-dirs.conf
# creates /var/lib/pgsql, and pgdata.conf's data directory uses no other.
rm /usr/lib/rpm-ostree/tmpfiles.d/postgresql19-server.conf
# PGDG's RPM gives postgres a login shell. rpm-ostree keeps the users that packages create in
# /usr/lib/passwd, which usermod does not edit.
sed -i '/^postgres:/s,:[^:]*$,:/usr/sbin/nologin,' /usr/lib/passwd
# The masks below stop the units that start by other means, whatever the preset enables.
rm -rf /etc/systemd/system/*
systemctl preset-all
# systemd-getty-generator adds a login prompt on the kernel's serial console.
# Masking the template drops it, and the console output stays readable.
systemctl mask serial-getty@.service
# NetworkManager-dispatcher runs its scripts as root on network changes, and the VM needs none of them.
# Nothing logs in, so systemd-homed has no home directory to manage.
systemctl mask NetworkManager-dispatcher.service getty@.service systemd-homed.service systemd-homed-activate.service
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

# A service takes service-restrictions.conf, and service-isolation.conf unless it is NetworkManager.
restrict_service() {
    mkdir -p /usr/lib/systemd/system/$1.service.d
    ln -s ../../service-restrictions.conf /usr/lib/systemd/system/$1.service.d/service-restrictions.conf
    if [[ $1 != NetworkManager ]]; then
        ln -s ../../service-isolation.conf /usr/lib/systemd/system/$1.service.d/service-isolation.conf
    fi
}
# A regular unit file that no package owns is one of this repository's. Its [Install] section enables
# it, and a service of it takes the restrictions, as Fedora's chronyd, nftables, and NetworkManager do.
for path in /usr/lib/systemd/system/*.{service,socket,timer}; do
    if [[ -L $path ]] || rpm -qf "$path" &> /dev/null; then continue; fi
    unit=${path##*/}
    echo "$unit" >&2
    if grep -q '^\[Install\]' "$path"; then systemctl enable "$unit"; fi
    if [[ $unit == *.service ]]; then restrict_service "${unit%.service}"; fi
done
for unit in chronyd nftables NetworkManager; do restrict_service $unit; done
for unit in stalwart-apply stalwart; do
    ln -s ../../run-as-stalwart.conf /usr/lib/systemd/system/$unit.service.d/run-as-stalwart.conf
done
for unit in boot-postgresql postgresql; do
    ln -s ../../pgdata.conf /usr/lib/systemd/system/$unit.service.d/pgdata.conf
done

# The build log lists every enabled unit, which the preset and the loop above settled.
systemctl list-unit-files --state=enabled >&2

bootc container lint
