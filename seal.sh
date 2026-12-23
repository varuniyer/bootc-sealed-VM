#!/usr/bin/env bash
set -euo pipefail

# This script runs in the sealing-tools image without a network, on the directory that build-and-publish.sh
# mounts at /sealed. The Secure Boot and PCR keys stay in KMS, so each step here stops where a
# signature is due, and build-and-publish.sh has KMS make it before the next step.
sealed=/sealed
systemd_boot=$sealed/systemd-boot
uki=$sealed/uki

# pesign signs through an NSS database, which here holds only the Secure Boot certificate.
create_pesign_database() {
    mkdir /tmp/nss
    certutil -N -d /tmp/nss --empty-password
    certutil -A -d /tmp/nss -n secureboot -t ,,P -i $sealed/secureboot.crt
}

# export_attributes writes the attributes that the signature on each EFI binary in the directory $1 covers.
export_attributes() {
    local binary
    create_pesign_database
    for binary in "$1"/*.efi; do
        pesign --certdir /tmp/nss -c secureboot -d sha256 -i "$binary" -E "$binary.sattrs"
    done
}

# build_uki builds the flattened image's UKI into the directory $1. The image is mounted at /target, and
# split-kernel-and-rootfs left its kernel in /kernel.
build_uki() {
    local kernel_version
    kernel_version=$(ls /target/kernel)
    bootc container ukify --rootfs /target --kernel-dir "/target/kernel/$kernel_version" -- --output "$1/$kernel_version.efi" "${@:2}"
}

case $1 in
    systemd-boot-attributes)
        mkdir $systemd_boot
        cp /usr/lib/systemd/boot/efi/systemd-boot*.efi $systemd_boot
        export_attributes $systemd_boot
        ;;
    # Fedora's crypto policy rejects SHA-1 signatures, so the PCR 11 policy covers the SHA-256 bank
    # alone. The signature covers PCR 11 only through leave-initrd. After vm-setup unlock-var, a step of
    # confined.json extends PCR 11 with sysinit, which ends the unlock for every later process.
    uki-policy)
        openssl genrsa -out /tmp/policy.key 2048
        build_uki /tmp --pcr-banks sha256 --pcr-private-key /tmp/policy.key --pcr-public-key $sealed/pcr.pub.pem --phases=enter-initrd:leave-initrd
        objcopy -O binary --only-section=.pcrsig /tmp/*.efi $sealed/pcr-policy.json
        ;;
    # The UKI's signature covers the embedded kernel, which systemd-stub starts without verifying it
    # again.
    uki-attributes)
        mkdir $uki
        build_uki $uki --pcrpkey $sealed/pcr.pub.pem --section ".pcrsig:@$sealed/pcr-signature.json"
        export_attributes $uki
        ;;
    # Attaches the signature KMS made over each binary's attributes in the directory $sealed/$2, and
    # names each signed binary with the suffix $3. bootctl installs a .signed binary in place of the
    # unsigned one beside it.
    attach)
        create_pesign_database
        mkdir "$sealed/$2/signed"
        for binary in "$sealed/$2"/*.efi; do
            pesign --certdir /tmp/nss -c secureboot -d sha256 -i "$binary" -I "$binary.sattrs" -R "$binary.sig" -o "$sealed/$2/signed/${binary##*/}${3-}"
            # The firmware accepts a binary only under this certificate, so a signature that fails
            # under it stops the build before the image is pushed.
            sbverify --cert $sealed/secureboot.crt "$sealed/$2/signed/${binary##*/}${3-}"
        done
        ;;
esac
