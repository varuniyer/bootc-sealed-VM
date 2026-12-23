#!/usr/bin/env bash
set -euo pipefail

# This script runs as root on a build instance (see infrastructure.yaml). The instance's role reads the build's
# parameters, signs with the KMS keys, pushes the image, and replaces the VM AMI.
dnf install -y -q podman skopeo gh openssl python3-virt-firmware
# The build reads JSON with the build's commands of commands/, which it compiles first with the newest
# Go release. go.dev names it, go-version carries the name to the go-release stage, and install-go.sh
# accepts the release only under Google's signature.
source "$PWD/fetch-url.sh"
go_version_answer=$(fetch_url 'https://go.dev/VERSION?m=text')
head -n 1 <<< "$go_version_answer" > go-version
bash "$PWD/install-go.sh" "$(<go-version)"
(cd commands && PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0 go build -trimpath -o ../build-commands/script-utils ./script-utils)
PATH=$PWD/build-commands:$PATH
# setting-assignments prints a shell variable assignment for each key in settings.json. A list
# becomes its items joined by ", ", the form the VM's parameters hold.
settings_assignments=$(script-utils setting-assignments < "$PWD/settings.json")
eval "$settings_assignments"
source "$PWD/scripts/imds.sh"
# The state machine tags the run's test and build instances with the execution's name.
BUILD_RUN=$(fetch_metadata tags/instance/BuildRun)

build_instance_id=$(fetch_metadata instance-id)
AWS_DEFAULT_REGION=$(fetch_metadata placement/region)
export AWS_DEFAULT_REGION
# A newer build ends every older one, whose image would otherwise replace this build's. EC2 reports
# launch times to the second, so the instance ID orders builds launched in the same second.
build_launch_time=$(aws ec2 describe-instances --instance-ids "$build_instance_id" --query 'Reservations[0].Instances[0].LaunchTime' --output text)
older_build_instance_ids=$(aws ec2 describe-instances --filters "Name=tag:Name,Values=$BUILD_INSTANCE_NAME" Name=instance-state-name,Values=pending,running \
    --query "Reservations[].Instances[?LaunchTime < '$build_launch_time' || LaunchTime == '$build_launch_time' && InstanceId < '$build_instance_id'][].InstanceId" --output text)
[ -z "$older_build_instance_ids" ] || \
    aws ec2 terminate-instances --instance-ids $older_build_instance_ids >/dev/null

sha256_hex() { sha256sum "$@" | cut -d' ' -f1; }
# sign_with_kms prints the base64 signature that the KMS key $1 makes over the file $3 with the algorithm $2.
sign_with_kms() { aws kms sign --key-id "$1" --signing-algorithm "$2" --message-type RAW --message "fileb://$3" --query Signature --output text; }

# fetch_attested downloads the asset $3 of the release $2 of the GitHub repository $1, and accepts it only when its
# attestation shows that the GitHub repository's workflow $4 built it from the source that the remaining
# gh attestation verify options name. GitHub serves a public repository's attestations without a login.
fetch_attested() {
    local hash
    fetch_url -o "$3" "https://github.com/$1/releases/download/$2/$3"
    hash=$(sha256_hex "$3")
    fetch_url "https://api.github.com/repos/$1/attestations/sha256:$hash" | script-utils attestation-bundles > "$3.jsonl"
    gh attestation verify "$3" --bundle "$3.jsonl" --repo "$1" --signer-workflow "$1/.github/workflows/$4" "${@:5}"
}
# The instance cloned the website's main to /root/website (see infrastructure.yaml), and its
# Containerfile pins each base image by digest. The rootfs stage copies the built tree from site/.
podman build --layers=false -o site /root/website

# The instance cloned each project's main to /root/project-sources (see infrastructure.yaml), and the
# projects-compile stage takes the source from project-sources/.
cp -r /root/project-sources .
# bootc's release workflow attests both archives, built from the commit the release tag names, and the
# bootc-rpm stage builds the image's bootc from them.
bootc_tag=$(fetch_latest_release_tag bootc-dev/bootc)
bootc_commit=$(fetch_url "https://api.github.com/repos/bootc-dev/bootc/commits/refs/tags/$bootc_tag" | script-utils member-text sha)
for archive in "bootc-${bootc_tag#v}.tar.zstd" "bootc-${bootc_tag#v}-vendor.tar.zstd"; do
    fetch_attested bootc-dev/bootc "$bootc_tag" "$archive" release.yml --source-digest "$bootc_commit"
done

IMAGE=$(aws sts get-caller-identity --query Account --output text).dkr.ecr.$AWS_DEFAULT_REGION.amazonaws.com/$IMAGE_REPOSITORY_NAME:latest
aws ecr get-login-password | podman login --password-stdin -u AWS "${IMAGE%%/*}"

# verify_signature fails unless the base64 signature $3 over the file $2 verifies under the PEM public key $1.
verify_signature() {
    base64 -d <<< "$3" > "$2.sig"
    openssl dgst -sha256 -verify "$1" -signature "$2.sig" "$2"
}
# fetch_kms_public_key writes the public half of the KMS key $1 to the PEM file $2.
fetch_kms_public_key() { aws kms get-public-key --key-id "$1" --query PublicKey --output text | base64 -d | openssl pkey -pubin -inform DER -out "$2"; }
# pesign wrote the attributes that each EFI binary's signature covers in the directory sealed/$1,
# and the Secure Boot key signs them.
sign_attributes() {
    local attributes
    for attributes in "sealed/$1"/*.sattrs; do
        sign_with_kms "$SECUREBOOT_KEY" RSASSA_PKCS1_V1_5_SHA_256 "$attributes" | base64 -d > "${attributes%.sattrs}.sig"
    done
}

# seal.sh runs without a network and exchanges files with this script through sealed/.
mkdir sealed
aws ssm get-parameter --name "${BUILD_PARAMETER_PATH}secureboot-certificate" --query Parameter.Value --output text > sealed/secureboot.crt
fetch_kms_public_key "$PCR_KEY" sealed/pcr.pub.pem
# The rootfs stage installs the image key's public half inside the composefs digest.
fetch_kms_public_key "$IMAGE_KEY" image.pub
# The base is Rawhide, and Fedora's update system names the release number whose key signs it, so
# each branching reaches the image without a change here.
fedora_release=$(fetch_url 'https://bodhi.fedoraproject.org/releases/?rows_per_page=100' | script-utils rawhide-release)
fedora/install-builder.sh "$fedora_release"
# Every stage this script builds starts from scratch or from an image this build made, so no stage pulls an image.
podman_build=(podman build --layers=false --pull=never -f Containerfile)
seal=(podman run --rm --network=none -v "$PWD/sealed:/sealed:Z")
flattened_mount=(--mount type=image,source=localhost/flattened,destination=/target)
"${podman_build[@]}" --target bootc-rpm -t localhost/bootc-rpm .
# copy_from_image copies the directory $2 of the image $1 into the directory $3.
copy_from_image() {
    local container
    container=$(podman create -q "$1")
    podman cp "$container:$2/." "$3"
    podman rm "$container" >/dev/null
}
# write_cache_statement writes the statement that the signature on the cache entry $1 covers. It binds the archive's hash
# to the entry's key, so an archive that S3 holds under another key fails the check.
write_cache_statement() {
    local archive_hash
    archive_hash=$(sha256_hex cache-entry.tar)
    echo "$1 $archive_hash" > cache-entry.statement
}
# The RPM bucket and the RPM cache key serve rebuilt packages and compiled Go programs alike, each under a key that
# hashes what shapes its build.
cached_keys=$(aws s3api list-objects-v2 --bucket "$RPM_BUCKET" --query 'Contents[].Key' --output text | tr '\t' '\n')
fetch_kms_public_key "$RPM_CACHE_KEY" rpm-cache.pub.pem
has_entry() { grep -qxF "$1" <<< "$cached_keys"; }
# restore_entry extracts into the directory $2 what the remaining tar arguments name from the cache entry $1. An entry
# counts only under the signature of the KMS key $RPM_CACHE_KEY, which S3 holds as the object's metadata.
restore_entry() {
    local cache_signature
    cache_signature=$(aws s3api get-object --bucket "$RPM_BUCKET" --key "$1" --query Metadata.signature --output text cache-entry.tar)
    write_cache_statement "$1"
    verify_signature rpm-cache.pub.pem cache-entry.statement "$cache_signature"
    tar -xf cache-entry.tar -C "$2" "${@:3}"
}
# store_entry writes the files of the directory $2 as the cache entry $1.
store_entry() {
    local cache_signature
    tar -C "$2" -cf cache-entry.tar .
    write_cache_statement "$1"
    cache_signature=$(sign_with_kms "$RPM_CACHE_KEY" ECDSA_SHA_256 cache-entry.statement)
    # The bucket refuses a write without If-None-Match, so no build replaces an entry.
    aws s3api put-object --bucket "$RPM_BUCKET" --key "$1" --body cache-entry.tar --metadata "signature=$cache_signature" --if-none-match '*' >/dev/null
}
# Each package under fedora/rebuilt is rebuilt from a current source RPM, Rawhide's or for the kernel the
# released Fedora's, which the fedora-source-rpms stage checks against that release's key.
"${podman_build[@]}" --build-arg "build_fedora_release=$BUILD_FEDORA_RELEASE" --target fedora-source-rpms -t localhost/fedora-source-rpms .
mkdir fedora-source-rpms fedora-rpms
copy_from_image localhost/fedora-source-rpms /source-rpms fedora-source-rpms
for package_directory in fedora/rebuilt/*; do
    name=${package_directory##*/}
    source_rpm=$(echo "fedora-source-rpms/$name"/*.src.rpm)
    source_hash=$(sha256_hex "$source_rpm")
    # Rawhide's current versions of the compiler and static libraries are part of the key, so a newer one rebuilds the package.
    versions=$(podman run --rm -v "$PWD/fedora-source-rpms:/source-rpms:ro,z" localhost/fedora-builder bash -euo pipefail -c '
        requirements=$(rpm -qp --requires "/source-rpms/$1")
        names=$(sed -nE "s/^(clang|lld|llvm|rust|golang|[^ (]+-static)( .*)?$/\1/p" <<< "$requirements")
        dnf -q repoquery --latest-limit=1 --qf "%{name}-%{evr}\n" gcc binutils annobin-plugin-gcc redhat-rpm-config $names' bash "${source_rpm#fedora-source-rpms/}")
    echo "$name builds with ${versions//$'\n'/ }"
    entry_key=$source_hash/$({ cat "$package_directory"/* rebuild-rpm.sh fedora/rebuild-packages.sh; echo "$versions"; } | sha256_hex).tar
    mkdir "fedora-rpms/$name"
    # Only the RPMs at the top of an entry's archive reach fedora-rpms/.
    if has_entry "$entry_key"; then
        restore_entry "$entry_key" "fedora-rpms/$name" --wildcards --no-wildcards-match-slash './*.rpm'
    else
        "${podman_build[@]}" --build-arg "source_rpm=${source_rpm#fedora-source-rpms/}" --target fedora-rpms -t localhost/fedora-rpms .
        copy_from_image localhost/fedora-rpms /fedora-rpms "fedora-rpms/$name"
        store_entry "$entry_key" "fedora-rpms/$name"
    fi
done
# A Go program holds its compiler and modules, and go.sum pins the modules, so each project's commit, the Go release, and
# the compile script make its key. A build compiles a project only when the bucket lacks the key.
mkdir project-binaries caddy-binary
for source_directory in project-sources/*; do
    project=${source_directory##*/}
    commit=$(git -C "$source_directory" rev-parse HEAD)
    echo "$project is at commit $commit"
    entry_key=go/$project/$(echo "$commit" | cat - go-version compile-projects.sh | sha256_hex).tar
    if has_entry "$entry_key"; then
        restore_entry "$entry_key" project-binaries "./$project"
    else
        "${podman_build[@]}" --build-arg "project=$project" --target projects-compile -t localhost/projects-compile .
        mkdir -p "project-builds/$project"
        copy_from_image localhost/projects-compile /build "project-builds/$project"
        store_entry "$entry_key" "project-builds/$project"
        cp -a "project-builds/$project/." project-binaries/
    fi
done
# Caddy's release tag fixes its source and the Go release that build.sh takes, so the tag, the compile's files, and the
# generator that derives its system call filter make its key.
caddy_tag=$(fetch_latest_release_tag caddyserver/caddy)
caddy_tag_object=$(git ls-remote https://github.com/caddyserver/caddy "refs/tags/$caddy_tag")
generator_tree=$(git -C project-sources/confined rev-parse HEAD:generator)
echo "Caddy $caddy_tag_object, generator $generator_tree"
entry_key=go/caddy/$(echo "$caddy_tag_object $generator_tree" | cat - caddy/build.sh caddy/allowed_signers install-go.sh google-linux-signing-key.pub | sha256_hex).tar
if has_entry "$entry_key"; then
    restore_entry "$entry_key" caddy-binary ./caddy ./caddy-system-calls.list
else
    "${podman_build[@]}" --build-arg "caddy_tag=$caddy_tag" --target caddy-compile -t localhost/caddy-compile .
    copy_from_image localhost/caddy-compile /build caddy-binary
    store_entry "$entry_key" caddy-binary
fi
# rpm-ostree's sandbox in the fedora-compose stage needs the capabilities and the FUSE device.
"${podman_build[@]}" --cap-add=all --security-opt label=disable --device /dev/fuse --target fedora-base -t localhost/fedora-base .

# containers/policy.json admits an image only under the image key's signature, as it does on the VM.
# podman and skopeo read that signature only once registries.d enables sigstore attachments.
install -D -m 0644 image.pub /etc/pki/containers/image.pub
cp containers/sigstore-attachments.yaml /etc/containers/registries.d/

"${podman_build[@]}" --target sealing-tools -t localhost/sealing-tools .
"${seal[@]}" localhost/sealing-tools bash /seal.sh systemd-boot-attributes
sign_attributes systemd-boot
"${seal[@]}" localhost/sealing-tools bash /seal.sh attach systemd-boot .signed

"${podman_build[@]}" --target flattened -t localhost/flattened .
"${seal[@]}" "${flattened_mount[@]}" localhost/sealing-tools bash /seal.sh uki-policy
script-utils pcr-policy-digest < sealed/pcr-policy.json | basenc -d --base16 > sealed/pcr-policy-digest
pcr_signature=$(sign_with_kms "$PCR_KEY" RSASSA_PKCS1_V1_5_SHA_256 sealed/pcr-policy-digest)
# /var unlocks only under a policy signature that verifies under the public half the UKI embeds.
verify_signature sealed/pcr.pub.pem sealed/pcr-policy-digest "$pcr_signature"
script-utils pcr-signature "$pcr_signature" < sealed/pcr-policy.json > sealed/pcr-signature.json
"${seal[@]}" "${flattened_mount[@]}" localhost/sealing-tools bash /seal.sh uki-attributes
sign_attributes uki
"${seal[@]}" localhost/sealing-tools bash /seal.sh attach uki

"${podman_build[@]}" --target sealed -t "$IMAGE" .
# Nothing reaches the registry until the run's test instance passes the checks of the sources this build holds.
source "$PWD/sources-hash.sh"
tested_hash=$(sources_hash "$(<go-version)" . project-sources/*)
for ((minute = 0; minute < 150; minute++)); do
    verdict_keys=$(aws s3api list-objects-v2 --bucket "$BUILD_LOG_BUCKET" --prefix "test-verdicts/$BUILD_RUN/" --query 'Contents[].Key' --output text)
    [ "$verdict_keys" = None ] || break
    sleep 60
done
[ "$verdict_keys" = "test-verdicts/$BUILD_RUN/$tested_hash-passed" ] || { echo "No passed test verdict covers the sources $tested_hash: $verdict_keys"; exit 1; }
# The build pushes the image under candidate. A stop before promotion leaves latest unchanged.
podman push --digestfile sealed/digest "$IMAGE" "docker://${IMAGE%:*}:candidate"

# The registry holds the signature as a sigstore attachment tagged with the signed image's digest.
# Its one layer is the signed payload, and the layer's annotation holds the signature.
digest=$(<sealed/digest)
signature_prefix=${digest%%:*}-
signature_tag=$signature_prefix${digest#*:}.sig
attachment=sealed/attachment
mkdir -p $attachment/blobs/sha256
# store_blob stores the file $1 as a blob of the attachment and prints its digest and size.
store_blob() {
    local hash size
    hash=$(sha256_hex "$1")
    size=$(stat -c %s "$1")
    cp "$1" "$attachment/blobs/sha256/$hash"
    printf 'sha256:%s %s\n' "$hash" "$size"
}
# print_document prints the printf template $1 filled with the rest. A JSON string holds a value as it is only when the
# value is printable ASCII with no quote and no backslash, so any other value stops the build.
print_document() {
    local LC_ALL=C value allowed='^[] !#-[^-~]*$'
    for value in "${@:2}"; do
        [[ $value =~ $allowed ]] || { echo "A sigstore document cannot hold $value as it is." >&2; return 1; }
    done
    # shellcheck disable=SC2059
    printf "$1" "${@:2}"
}
print_document '{"critical":{"identity":{"docker-reference":"%s"},"image":{"docker-manifest-digest":"%s"},"type":"cosign container image signature"},"optional":null}' "$IMAGE" "$digest" > sealed/payload
payload_blob=$(store_blob sealed/payload)
read -r payload_digest payload_size <<< "$payload_blob"
print_document '{"architecture":"","os":"","config":{},"rootfs":{"type":"layers","diff_ids":["%s"]}}' "$payload_digest" > sealed/config
config_blob=$(store_blob sealed/config)
read -r config_digest config_size <<< "$config_blob"
image_signature=$(sign_with_kms "$IMAGE_KEY" ECDSA_SHA_256 sealed/payload)
verify_signature image.pub sealed/payload "$image_signature"
print_document '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"%s","size":%s},"layers":[{"mediaType":"application/vnd.dev.cosign.simplesigning.v1+json","digest":"%s","size":%s,"annotations":{"dev.cosignproject.cosign/signature":"%s"}}]}' \
    "$config_digest" "$config_size" "$payload_digest" "$payload_size" "$image_signature" > sealed/manifest
manifest_blob=$(store_blob sealed/manifest)
read -r manifest_digest manifest_size <<< "$manifest_blob"
printf '{"imageLayoutVersion":"1.0.0"}' > $attachment/oci-layout
print_document '{"schemaVersion":2,"manifests":[{"mediaType":"application/vnd.oci.image.manifest.v1+json","digest":"%s","size":%s}]}\n' "$manifest_digest" "$manifest_size" > $attachment/index.json
skopeo copy "oci:$attachment" "docker://${IMAGE%:*}:$signature_tag"
# candidate and latest share the attachment. --remove-signatures keeps skopeo from writing it again.
skopeo --policy containers/policy.json copy --preserve-digests --remove-signatures "docker://${IMAGE%:*}@$digest" "docker://$IMAGE"
# The registry keeps the signature of the image under latest alone. A delete by tag removes the tag,
# and ECR deletes an attachment that no tag names. The log names a tag that a call left, and the
# next build removes it.
other_signature_tags=$(aws ecr list-images --repository-name "$IMAGE_REPOSITORY_NAME" --filter tagStatus=TAGGED --query "imageIds[?starts_with(imageTag, '$signature_prefix') && imageTag != '$signature_tag'].imageTag" --output text)
for other_signature_tag in $other_signature_tags; do
    aws ecr batch-delete-image --repository-name "$IMAGE_REPOSITORY_NAME" --image-ids "imageTag=$other_signature_tag" --query 'failures[].[imageId.imageTag, failureCode]' --output text
done

# The image installs itself onto the instance's second volume, which becomes the VM AMI's
# snapshot. --generic-image leaves the instance's own firmware variables alone.
volume=$(aws ec2 describe-volumes --filters "Name=attachment.instance-id,Values=$build_instance_id" Name=attachment.device,Values=/dev/sdf --query 'Volumes[0].VolumeId' --output text)
GRAPH_ROOT=$(podman info --format '{{.Store.GraphRoot}}')
podman run --rm --privileged --pid=host --security-opt label=type:unconfined_t -v /dev:/dev -v "$GRAPH_ROOT:/var/lib/containers/storage" \
  "$IMAGE" bootc install to-disk --generic-image --composefs-backend --bootloader systemd --filesystem ext4 --root-size 30G "/dev/disk/by-id/nvme-Amazon_Elastic_Block_Store_${volume/-/}"
sync
snapshot=$(aws ec2 create-snapshot \
    --volume-id "$volume" \
    --description "$VM_AMI_NAME" \
    --tag-specifications "ResourceType=snapshot,Tags=[{Key=Name,Value=$VM_AMI_NAME}]" \
    --query SnapshotId --output text)
# The waiter gives up after ten minutes, and a first snapshot of the volume can take longer.
for attempt in 1 2; do
    aws ec2 wait snapshot-completed --snapshot-ids "$snapshot" && break
    wait_status=$?
    [ "$attempt" = 1 ] || exit "$wait_status"
done

# The VM's firmware trusts only this certificate, as its platform key, key exchange key, and signature
# database. The GUID names the entries' owner, and a fixed one keeps PCR 7 the same for every VM.
owner_guid=6e0c3a2a-58c5-4b0b-9d2f-7b7a3c1f4e11
virt-fw-vars --set-pk $owner_guid sealed/secureboot.crt --add-kek $owner_guid sealed/secureboot.crt --add-db $owner_guid sealed/secureboot.crt --secure-boot --output-aws sealed/uefi-data
old_vm_ami=$(aws ec2 describe-images --owners self --filters "Name=name,Values=$VM_AMI_NAME" --query 'Images[].[ImageId,BlockDeviceMappings[0].Ebs.SnapshotId]' --output text)
if [ -n "$old_vm_ami" ]; then
    read -r old_vm_ami_id old_snapshot <<< "$old_vm_ami"
    aws ec2 deregister-image --image-id "$old_vm_ami_id"
    aws ec2 delete-snapshot --snapshot-id "$old_snapshot"
fi
aws ec2 register-image --name "$VM_AMI_NAME" --architecture arm64 --boot-mode uefi --tpm-support v2.0 --ena-support --virtualization-type hvm --root-device-name /dev/sda1 \
    --block-device-mappings "DeviceName=/dev/sda1,Ebs={SnapshotId=$snapshot,VolumeType=gp3}" --tag-specifications "ResourceType=image,Tags=[{Key=Name,Value=$VM_AMI_NAME}]" --uefi-data "$(<sealed/uefi-data)" >/dev/null

# Each build that reaches this point publishes a GitHub release, under the token that set-github-token stores.
{
    echo "dependency Go $(<go-version)"
    echo "dependency Caddy $caddy_tag"
    podman run --rm --network=none localhost/flattened tailscale version | sed -n '1s/^/dependency Tailscale /p'
    # A source RPM's name is <name>-<version>-<release>.src.rpm, and a key package has none.
    podman run --rm --network=none "${flattened_mount[@]}" localhost/fedora-builder rpm --root /target -qa --qf '%{sourcerpm}\n' |
        sed -nE 's/^(.+)-([^-]+-[^-]+)\.src\.rpm$/package \1 \2/p'
} > inputs.txt
aws ssm get-parameters --names "$BUILD_PARAMETER_PATH$GITHUB_TOKEN_PARAMETER" --with-decryption --query 'Parameters[].Value' --output text |
    bash publish-release.sh "$GITHUB_REPOSITORY" inputs.txt . /root/website project-sources/*
