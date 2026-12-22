# Deployment & Configuration

Under `/bootc-vm/` in Parameter Store, `./vm-resources provision` records the primary domain, website and mail alias domains, ACME email address, MTA-STS policy, mail user, DKIM selector, tunnel name, tunnel CA certificate, DKIM, Web Push, and WireGuard public keys, relay username, relay host, and deSEC token ID. It sends the PostgreSQL password hash in the encrypted `postgresql-experiments-password-hash` parameter. It sends the mail password hash, DKIM and Web Push private keys, the relay password, deSEC token, tunnel CA key, and VM's WireGuard private key in the encrypted `pending-secrets` parameter. `./vm-resources add-device` writes the `wireguard-devices` list, with the devices' preshared key hashes, and sends their preshared keys through `pending-secrets`. The commands remove the boot secrets after the VM stores the pending secrets and PostgreSQL answers (see [Verify PostgreSQL Access](#3-verify-postgresql-access) and [Secret Handling](hardening.md#secrets)).

## 1. Prepare the Machine, Accounts, and Settings
Install Podman, git, the AWS CLI, and wireguard-tools, and sign the AWS CLI in as an identity that can create IAM roles. Run `./build-vm-resources.sh`, which compiles `./vm-resources` in Red Hat's Go image once `gofmt`, `go vet`, and the module's tests pass. It pulls the image under `containers/base-image-policy.json`, which accepts it only when its sigstore signature verifies against Red Hat's release key 3. `vm-resource-commands/go.sum` pins every module, and Go's checksum database checks each one the compile downloads. The commands take only the AWS sign-in in `~/.aws` and the WireGuard interface from the machine.

`./vm-resources provision` places the VM in the account's default VPC.

deSEC must serve the zones that hold `<DOMAIN>` and every `WEBSITE_ALIAS_DOMAINS` and `MAIL_ALIAS_DOMAINS` domain. The `provision`, `apply-settings`, `deprovision`, and `publish-tlsa` commands each ask for a deSEC token-management token and write DNS through a token they create for that run, named for the command, whose policies deny every record except the ones the run sets ([Provision the VM](deployment.md#2-provision-the-vm) lists `provision`'s). The run deletes its token on exit and leaves the token-management token. `provision` also creates the `stalwart` token, which the VM keeps (see [Provision the VM](deployment.md#2-provision-the-vm)). Create the token-management token in deSEC's web interface, named `token-management`, with only the token-management switch on, before you provision. Revoke it once `./vm-resources publish-tlsa` has set the TLSA record, and create a new one for each later run of those commands.

deSEC stops accepting a run's token four hours after its creation, so a token that a killed run left ends by itself. When deSEC answers a request with its rate limit, the command waits the seconds deSEC names, without a message, and then sends the request again.

Reserve the VM's address before provisioning:
```bash
./vm-resources reserve-address
```
The command allocates an Elastic IP address tagged `bootc-ip` while none exists, and a rerun changes nothing. The address stays the account's across reprovisioning, so the DNS records never name an address that AWS could give another account. Stalwart sends through SES's SMTP interface, so no receiving server checks the address's reverse DNS record.

EC2 blocks outbound TCP 25, so Stalwart sends every message for another domain through [Amazon SES](https://aws.amazon.com/ses/)'s SMTP interface on port 465, and SES's servers deliver it. `./vm-resources create-ses-identity` creates the SES identity of `<DOMAIN>` with Easy DKIM and the MAIL FROM domain `bounce.<DOMAIN>`, and publishes its three DKIM CNAME records and the MAIL FROM domain's MX and SPF records through deSEC. A rerun changes nothing. Once SES shows the identity as verified, `./vm-resources request-ses-production-access` asks AWS to lift the sandbox's limits, because a sandbox account sends only to verified recipients. AWS answers within 96 hours, and the command asks once, while no request is pending or denied. MX stays with the VM, so SES handles only outbound mail.

`./vm-resources provision` ends by reaching PostgreSQL over WireGuard, so the machine that runs it must be a device among the VM's peers (see [Access](access.md)). A new VM keeps the devices but not their preshared keys, so `provision` stops while no operator device has a preshared key for it. `./vm-resources publish-tlsa` needs an operator device, the only type that reaches the VM's port 25. Make the machine's key and preshared key in your home directory, outside the repository, so no `git add` takes them, and add them before the first run:
```bash
(umask 077; wg genkey > ~/vm-wireguard.key; wg genpsk > ~/vm-wireguard.psk)
{ wg pubkey < ~/vm-wireguard.key; cat ~/vm-wireguard.psk; } | ./vm-resources add-device --operator <NAME>
```
Delete both files once the machine's tunnel holds the two keys (see [Access](access.md)).

Then edit these settings in `settings.json`, and the registry's region in `containers/policy.json`:
- `VM_INSTANCE_TYPE` and `VM_BOOT_VOLUME_SIZE` set the VM's instance type and the size of its EBS boot volume in GiB. The root partition takes the 30 GiB that `build-and-publish.sh` passes to `bootc install`, and `/var` takes the rest. The image is arm64, so `VM_INSTANCE_TYPE` must be a Graviton type, and one that AWS lists for precision time placement groups (see [Clock](hardening.md#host)).
- `BUILD_INSTANCE_TYPE` and `BUILD_FEDORA_RELEASE` set the Graviton instance type of the build instances and the Fedora release whose newest arm64 cloud AMI they boot. The image itself follows Rawhide (see [Rawhide](architecture.md)).
- `DOMAIN` is the primary domain, which Caddy serves and Stalwart receives mail for, and it fills `{$DOMAIN}` in the Caddyfile.
- `ACME_EMAIL` is the email address for Caddy's and Stalwart's ACME accounts.
- `WEBSITE_ALIAS_DOMAINS` lists at least one domain that permanently redirects to the same path on `https://<DOMAIN>`. Each redirect carries the site's HSTS header, which covers subdomains, so a browser that visited one of these domains refuses plain HTTP for its subdomains for a year.
- `MAIL_USER` is the local part of the one Stalwart mailbox, which also takes every other address at the mail domains.
- `MAIL_ALIAS_DOMAINS` lists the domains, possibly none, whose mail Stalwart delivers to the same mailbox as `<DOMAIN>`'s.
- `MTA_STS_MODE` sets the MTA-STS policy's mode, which is `enforce`, `testing`, or `none`, and `MTA_STS_MAX_AGE` sets the seconds a sender keeps the policy.
- `WEBSITE_REPOSITORY` is the name of the website's CodeCommit repository (see [Site](architecture.md)).
- `CONFINED_REPOSITORY`, `DAVID_REPOSITORY`, `SOLOMAIL_REPOSITORY`, and `GOLOGDB_REPOSITORY` are the names of the CodeCommit repositories of the `confined`, `david`, `solomail`, and `gologdb` projects (see [Project Sources](architecture.md)).
- In `containers/policy.json`, the `*.dkr.ecr.<REGION>.amazonaws.com` key names the region of the registry whose images the VM accepts. The `vm-resources` commands read the region from it.

Write `DOMAIN` and each alias domain as two or more labels of ASCII letters, digits, and inner hyphens, separated by dots. Write internationalized labels in their `xn--` form. Write `ACME_EMAIL` as an address at such a name whose local part holds only ASCII letters, digits, and the characters `._+-`. The VM's boot stops on any other form (see [Parameter Checks](hardening.md#secrets)).

`./vm-resources apply-settings` applies the settings a running deployment can take (see [How do I change a setting?](faq.md#how-do-i-change-a-setting)), and every other setting takes a new VM (see [Reprovisioning](reprovisioning.md)).

The AWS CLI commands these pages run in your shell take the region from `./vm-resources region`, which prints the region in `containers/policy.json`. Set it in the repository root before them:
```bash
AWS_DEFAULT_REGION=$(./vm-resources region)
export AWS_DEFAULT_REGION
```

`./vm-resources provision` prompts for these secrets without echoing them:
- The deSEC token-management token is the first secret, and the command sends it only to deSEC.
- The PostgreSQL `experiments` password and the mail password are each printable ASCII, and the mail password has at most 72 bytes. The command hashes the PostgreSQL password with SCRAM-SHA-256 and the mail password with bcrypt, so only the hashes reach Parameter Store. Only the new VM's PostgreSQL bootstrap reads the PostgreSQL hash.

The commands hold each secret and password hash in their own memory and send it only inside a request, in its body or its Authorization header, so it stays out of argv, the environment, shell history, and local disk.

Commit the edited settings, then create this repository's, the website's, and the four projects' CodeCommit repositories and push `main` to each before you provision. `./vm-resources create-codecommit-repositories` creates the ones that are missing, outside the stack, so deleting the stack leaves them. A push before the stack exists starts no build.
```bash
./vm-resources create-codecommit-repositories
git config credential.https://git-codecommit.<REGION>.amazonaws.com.helper '!aws codecommit credential-helper $@'
git config credential.https://git-codecommit.<REGION>.amazonaws.com.UseHttpPath true
git remote add codecommit https://git-codecommit.<REGION>.amazonaws.com/v1/repos/bootc-sealed-vm
git push codecommit main
```

In the website's checkout, run the `git` commands with `<WEBSITE_REPOSITORY>` in place of `bootc-sealed-vm`. Each push runs the credential helper through the machine's own AWS CLI.

In each project's checkout, give `origin` a second push URL, so one `git push` updates GitHub and the project's CodeCommit repository. The first command keeps the GitHub URL as a push URL, because a configured push URL replaces the fetch URL for pushes. The two `git config credential` commands above apply in each checkout too.
```bash
origin_url=$(git remote get-url origin)
git remote set-url --add --push origin "$origin_url"
git remote set-url --add --push origin https://git-codecommit.<REGION>.amazonaws.com/v1/repos/<PROJECT_REPOSITORY>
git push origin main
```

## 2. Provision the VM
```bash
./vm-resources provision
```
The command runs while no VM exists. It creates the signing keys, the stack, the DNS records, and the VM's parameters, waits for a VM AMI, and creates the VM from it. A rerun after a run that stopped finishes that run, and makes no secret again while a stored one still holds: the mail password's hash while the typed password matches it, the PostgreSQL hash while the typed password verifies against it, the DKIM, Web Push, and WireGuard keys while Parameter Store records their public halves, the tunnel CA's key while Parameter Store records its certificate, the SES access key while Parameter Store records its ID, and Stalwart's deSEC token while its scope holds.

Each such secret enters `pending-secrets` before the parameter that records its public half, digest, or ID. While no VM exists, a recorded parameter without its pending secret therefore describes a VM that is gone, and the command stops and names `deprovision`. A run changes nothing once the VM has stored its boot secrets, which the `pending-secrets` and `postgresql-experiments-password-hash` parameters carry. It names the commands that change a running deployment (see [FAQ](faq.md)) and `deprovision` (see [Reprovisioning](reprovisioning.md)).

`provision` also deploys `infrastructure.yaml` as the `bootc` CloudFormation stack, which holds the deployment's other resources: this repository's ECR repository, the build's launch template, state machine, and daily and push rules, two buckets, the IAM roles, the `bootc-build` and `bootc-vm` security groups, a precision time placement group (see [Clock](hardening.md#host)), and a network interface. The `bootc-build-logs-<ACCOUNT_ID>` bucket holds the build log, and the `bootc-build-rpms-<ACCOUNT_ID>` bucket holds the rebuilt packages. The `bootc-build` security group admits nothing inbound to the build instances and only TCP 80 and 443 outbound. The `bootc-vm` security group admits TCP 80, 443, and 25, and UDP on the port in `wireguard/wireguard-port.env` for WireGuard. Each VM attaches the network interface, which holds the `bootc-ip` address that `./vm-resources reserve-address` allocated.

Each role grants only what its holder does. The build instances' role clones this repository's, the website's, and the four projects' CodeCommit repositories, reads the build's parameters and the public halves of the PCR, image, and RPM cache keys, signs with the four keys, reads and adds entries in the RPM bucket, pulls the previous image, pushes the new one, removes earlier images' signatures, replaces the VM AMI, terminates older build instances, and uploads the build log. It snapshots only a build instance's volume, and it registers, deregisters, and deletes only an AMI and a snapshot that carry the VM AMI's name as their `Name` tag. The state machine's role launches a build instance only from the `bootc-build` launch template and only from an AMI of Fedora's account. The VM's instance role reads its own parameters and pulls its image.

KMS creates each of the four keys whose alias is missing: `alias/bootc-secureboot`, `alias/bootc-pcr`, `alias/bootc-image`, and `alias/bootc-rpm-cache`. The command takes a key that already carries an alias only when KMS made its key material, it is a single-Region key, and its type and usage are the ones the command would create, and it stops otherwise. When the `secureboot-certificate` parameter is missing, the command creates the Secure Boot certificate around the Secure Boot key's public half and signs it with a key it discards, because the firmware matches the certificate itself. Later runs reuse every key.

`provision` stops before it asks for a secret when one of this repository's, the website's, and the four projects' CodeCommit repositories has no `main` branch (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), or when the `bootc-ip` address is missing. While no VM AMI exists and no build is running, or when it made a new Secure Boot certificate, it starts a build. It waits for the VM AMI before creating the VM and stops if a build it saw ends without one. Before the build instance appears, the command uses `states:DescribeExecution` on the execution it started. If the execution fails, the command reports its ARN and status.

Every run sets these records through deSEC's API before it creates the VM, and writes only the ones whose values differ. Each write replaces the whole record list of its name and type, so no stale value stays beside a new one. An SPF write replaces only the `v=spf1` value of its TXT set, which keeps its other values, such as site verifications.
- The A records of `<DOMAIN>`, `mail.<DOMAIN>`, `mta-sts.<DOMAIN>`, every `WEBSITE_ALIAS_DOMAINS` domain, and `mta-sts.` under every `MAIL_ALIAS_DOMAINS` domain hold the `bootc-ip` address.
- CAA records let only Let's Encrypt issue certificates for `<DOMAIN>`, `mta-sts.<DOMAIN>`, every `WEBSITE_ALIAS_DOMAINS` domain, and `mta-sts.` under every `MAIL_ALIAS_DOMAINS` domain through the HTTP-01 and TLS-ALPN-01 challenges that Caddy answers, and for `mail.<DOMAIN>` and `vm.<DOMAIN>` through the DNS-01 challenges that Stalwart answers.
- `<DOMAIN>` and every `MAIL_ALIAS_DOMAINS` domain each get an MX record naming `mail.<DOMAIN>`.
- `<DOMAIN>` gets the DKIM key's public half at `mail._domainkey.<DOMAIN>` and the SPF value `v=spf1 include:amazonses.com -all`, which names SES's servers as the domain's only senders. The mailbox sends as `<DOMAIN>` alone.
- Every `MAIL_ALIAS_DOMAINS` domain gets `v=spf1 -all`, so it receives mail and authorizes no sender.
- Every `WEBSITE_ALIAS_DOMAINS` domain outside `MAIL_ALIAS_DOMAINS` gets a null MX and `v=spf1 -all`, so it refuses mail and authorizes no sender.
- `vm.<DOMAIN>` gets an A record holding `10.0.0.1`, the VM's tunnel address, under which WireGuard peers reach its services (see [Access](access.md)).
- `<DOMAIN>` and every `MAIL_ALIAS_DOMAINS` domain each get an `_mta-sts` TXT record whose id hashes the MTA-STS policy that `MTA_STS_MODE` and `MTA_STS_MAX_AGE` define, so senders fetch the policy again whenever it changes. Caddy serves the one policy under every `mta-sts.` name, and its `mx` line names `mail.<DOMAIN>`, which every mail domain's MX record names.
- The command deletes the `_25._tcp.mail.<DOMAIN>` TLSA record, because the new VM's Stalwart generates a new key.

Stalwart's one certificate covers `mail.<DOMAIN>` and `vm.<DOMAIN>`, whose address only a DNS-01 challenge reaches. Stalwart writes each challenge's TXT record through a deSEC token named `stalwart`, which `provision` creates with the token-management token and sends through `pending-secrets`. The token's policies deny every record but the TXT sets at `_acme-challenge.mail.<DOMAIN>` and `_acme-challenge.vm.<DOMAIN>`, and deSEC accepts it only from the `bootc-ip` address. Parameter Store records the token's ID, and a run makes a new token, deleting any other named `stalwart`, when Parameter Store records no ID, deSEC lacks that token, or the token's policies or address differ. A new VM therefore gets a new token.

The commands leave `_dmarc` and `_smtp._tls` records alone, so DMARC and TLS reports keep going to the addresses those records name. Stalwart itself sends no DMARC, SPF, DKIM, or TLS reports to other domains, so the VM sends only the mailbox's own mail.

`./vm-resources publish-tlsa` sets the `_25._tcp.mail.<DOMAIN>` TLSA record for DANE. It reads Stalwart's certificate over WireGuard on port 25, because many networks block outbound 25, and pins its key only when the certificate chains to one of Let's Encrypt's roots in `letsencrypt-roots.pem` and is valid for `mail.<DOMAIN>`. Otherwise it exits with an error and changes nothing, so a passing network fault leaves a valid record in place. It reads the domain from the VM's parameters and prompts only for a deSEC token-management token. Run it from an operator device once Stalwart has its certificate. Stalwart reuses the key across renewals, so the record stays valid until a reprovision creates a new `/var`.

## 3. Verify PostgreSQL Access
After it creates the VM, `provision` waits until PostgreSQL accepts connections over WireGuard, under TLS that the tunnel CA's certificate verifies. PostgreSQL answers only after `boot-configuration.sh` has stored the pending secrets and the PostgreSQL bootstrap has succeeded. Until then, every boot stores the pending secrets again and retries the bootstrap.

This machine reaches PostgreSQL only once its WireGuard interface names the VM's public key, which `provision` records before it creates the VM, so bring the interface up while the command waits (see [Access](access.md)). Once PostgreSQL answers, the command removes the boot secrets from Parameter Store, and a rerun of `provision` finishes a removal that a stopped run left undone. `./vm-resources remove-boot-secrets` changes nothing when none remain. While a VM exists it stops and names the command to run again, because it saw no boot of that VM begin.

A command that reboots the running VM so it stores new pending secrets first reads the key of PostgreSQL's certificate over WireGuard, which each boot makes anew (see [Tunnel TLS](hardening.md#network)). After the reboot it waits until PostgreSQL accepts connections under another key, which only a later boot serves, and then removes the boot secrets. A failed connection counts as no answer, so the command reboots the VM only once PostgreSQL has answered. If a wait does not end, see [FAQ](faq.md). Once it finishes, connect with psql as in [Access](access.md). When psql reports `password authentication failed for user "experiments"`, see [FAQ](faq.md).
