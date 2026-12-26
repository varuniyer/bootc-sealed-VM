# Deployment & Configuration

Under `/sealed-go-linux-vm/` in Parameter Store, `./vm-resources provision` records the primary domain, website and mail alias domains, ACME email address, MTA-STS mode and maximum age, mail user, DKIM selector and public key, relay username and host, and deSEC token ID. It sends the secrets in the encrypted `pending-secrets` parameter: the hashes of the mail and GoLogDB administrative passwords, the DKIM private key, the relay password, the VM's deSEC token, the Tailscale auth key, and a boot request token. The command removes `pending-secrets` once the VM has stored it (see [Verify the First Boot](#4-verify-the-first-boot) and [Secret Handling](hardening.md#secrets)).

## 1. Prepare the Machine, Accounts, and Settings

Install Go 1.27 or newer, Podman, git, the AWS CLI, and Tailscale, and sign the AWS CLI in as an identity that can create IAM roles. Run `go -C commands run ./build-vm-resources`, which compiles `./vm-resources` in Red Hat's Go image once `gofmt`, `go vet`, and the module's tests pass. It pulls the image under `containers/base-image-policy.json`, which accepts it only when its sigstore signature verifies against Red Hat's release key 3. `vm-resource-commands/go.sum` pins every module, and Go's checksum database checks each one the compile downloads. The commands take the AWS sign-in in `~/.aws` and the tailnet connection from the machine.

The build takes its tools from the builder image, which publisher instances publish (see [Publish the First Builder](#2-publish-the-first-builder)).

`./vm-resources provision` places the VM in the account's default VPC.

In your Tailscale tailnet, turn on MagicDNS and HTTPS certificates, and join this machine to it. In the admin console's Services page, define `david` with `tcp:443`, `solomail` with `tcp:465` and `tcp:993`, and `gologdb` with `tcp:7001`. In the access controls, give the VM's tag an owner, let it approve itself as each Service's host, and grant your machines the Services:
```json
"tagOwners": {"tag:sealed-go-linux-vm": ["autogroup:admin"]},
"autoApprovers": {"services": {"svc:david": ["tag:sealed-go-linux-vm"], "svc:solomail": ["tag:sealed-go-linux-vm"], "svc:gologdb": ["tag:sealed-go-linux-vm"]}},
"grants": [{"src": ["autogroup:member"], "dst": ["svc:david", "svc:solomail", "svc:gologdb"], "ip": ["*"]}]
```
The VM joins under the name `sealed-go-linux-vm` with a one-time auth key that you generate in the admin console with the tag `tag:sealed-go-linux-vm`, which a Service host must have.

deSEC must serve the zones that hold `<DOMAIN>` and every `WEBSITE_ALIAS_DOMAINS` and `MAIL_ALIAS_DOMAINS` domain. The `provision`, `apply-settings`, `create-ses-identity`, and `deprovision` commands each ask for a deSEC token-management token and write DNS through a token they create for that run, named for the command, whose policies deny every record except the ones the run sets. The run deletes its token on exit and leaves the token-management token. `provision` also creates the `solomail` token, which the VM keeps (see [Provision the VM](#3-provision-the-vm)). Create the token-management token in deSEC's web interface, named `token-management`, with only the token-management switch on. Revoke it after each use, and create a new one for each later run of those commands.

deSEC stops accepting a run's token four hours after its creation, so a token that a killed run left ends by itself. When deSEC answers a request with its rate limit, the command waits the seconds deSEC names, without a message, and then sends the request again.

Reserve the VM's address before provisioning:
```bash
./vm-resources reserve-address
```
The command allocates an Elastic IP address tagged `sealed-go-linux-ip` while none exists, and a rerun changes nothing. The address stays the account's across reprovisioning, so the DNS records never name an address that AWS could give another account.

EC2 blocks outbound TCP 25, so SoloMail sends every message for another domain through [Amazon SES](https://aws.amazon.com/ses/)'s SMTP interface on port 465, and SES's servers deliver it. `./vm-resources create-ses-identity` creates the SES identity of `<DOMAIN>` with Easy DKIM and the MAIL FROM domain `bounce.<DOMAIN>`, and publishes its three DKIM CNAME records and the MAIL FROM domain's MX and SPF records through deSEC. A rerun changes nothing. Once SES shows the identity as verified, `./vm-resources request-ses-production-access` asks AWS to lift the sandbox's limits, because a sandbox account sends only to verified recipients. AWS answers within 96 hours, and the command asks once, while no request is pending or denied. MX stays with the VM, so SES handles only outbound mail.

Then edit these settings in `settings.json`:
- `REGION` is the AWS region of the deployment's resources.
- `VM_INSTANCE_TYPE` and `VM_BOOT_VOLUME_SIZE` set the VM's instance type and the size of its EBS boot volume in GiB. The ESP takes 1 GiB, each of the two root slots takes 4 GiB, and `/var` takes the rest. The image is arm64, so `VM_INSTANCE_TYPE` must be a Graviton type, and one that AWS lists for precision time placement groups (see [Clock](hardening.md#host)).
- `TEST_INSTANCE_TYPE` sets the Graviton instance type of the test instances (see [Tests](architecture.md)).
- `PUBLISHER_INSTANCE_TYPE` sets the Graviton instance type of the publisher instances, which boot the same AMI as the build instances.
- `BUILD_INSTANCE_TYPE` and `BUILD_FEDORA_RELEASE` set the Graviton instance type of the build instances and the Fedora release whose newest arm64 cloud AMI they boot.
- `DOMAIN` is the primary domain, which Caddy serves and SoloMail receives mail for, and it fills `{$DOMAIN}` in the Caddyfile.
- `ACME_EMAIL` is the email address for Caddy's ACME account.
- `WEBSITE_ALIAS_DOMAINS` lists at least one domain that permanently redirects to the same path on `https://<DOMAIN>`. Each redirect carries the site's HSTS header, which covers subdomains, so a browser that visited one of these domains refuses plain HTTP for its subdomains for a year.
- `MAIL_USER` is the local part of the one mailbox, which also takes every other address at the mail domains. It is also DAVid's user name.
- `MAIL_ALIAS_DOMAINS` lists the domains, possibly none, whose mail SoloMail delivers to the same mailbox as `<DOMAIN>`'s.
- `MTA_STS_MODE` sets the MTA-STS policy's mode, which is `enforce`, `testing`, or `none`, and `MTA_STS_MAX_AGE` sets the seconds a sender keeps the policy.
- `WEBSITE_REPOSITORY` is the name of the website's CodeCommit repository (see [Site](architecture.md)).
- `CONFINED_REPOSITORY`, `DAVID_REPOSITORY`, `SOLOMAIL_REPOSITORY`, `GOLOGDB_REPOSITORY`, `PHC_CLOCK_SYNC_REPOSITORY`, and `EROFS_VERITY_IMAGE_REPOSITORY` are the names of the CodeCommit repositories of the six projects (see [Project Sources](architecture.md)).
- `SIGNED_GO_BUILD_REPOSITORY` is the name of the CodeCommit repository that holds signed-go-build's source, which the build compiles (see [GitHub Releases](architecture.md)).
- `SOLOMAIL_GOMEMLIMIT` and `GOLOGDB_GOMEMLIMIT` set, in bytes, the `GOMEMLIMIT` of SoloMail and GoLogDB, the soft limit toward which each one's garbage collector works.
- `SOLOMAIL_LARGE_MESSAGE_COUNT` sets how many messages of more than 1 MiB SoloMail holds at a time.
- `GOLOGDB_REQUEST_SEMAPHORE_BYTES`, at least 64 MiB, and `GOLOGDB_REPLY_SEMAPHORE_BYTES`, at least 8 MiB, set in bytes how much GoLogDB holds at a time for large requests and for scan and multi-get replies.
- `BUILDER_KEY` is the alias of the KMS key that signs the builder image.
- `REPOSITORY` is the name of this repository's CodeCommit repository.
- `GITHUB_REPOSITORY` is the GitHub repository, as `<owner>/<name>`, on which each build publishes its release (see [GitHub Releases](architecture.md)).
- `GITHUB_TOKEN_PARAMETER` is the name, under `BUILD_PARAMETER_PATH`, of the parameter that holds the GitHub token.

Write `DOMAIN` and each alias domain as two or more labels of ASCII letters, digits, and inner hyphens, separated by dots. Write internationalized labels in their `xn--` form. Write `ACME_EMAIL` as an address at such a name whose local part holds only ASCII letters, digits, and the characters `._+-`. The VM's boot stops on any other form (see [Parameter Checks](hardening.md#secrets)).

`./vm-resources apply-settings` applies the settings a running deployment can take (see [How do I change a setting?](faq.md#how-do-i-change-a-setting)), and every other setting takes a new VM (see [Reprovisioning](reprovisioning.md)).

The AWS CLI commands these pages run in your shell take the region from `./vm-resources region`, which prints `REGION`. Set it in the repository root before them:
```bash
AWS_DEFAULT_REGION=$(./vm-resources region)
export AWS_DEFAULT_REGION
```

`./vm-resources provision` prompts for these secrets without echoing them, in this order:
- SoloMail and DAVid both check the mail password.
- The administrative password is GoLogDB's.
- The auth key is Tailscale's, for one use.
- The command sends the deSEC token-management token only to deSEC.

Each password holds printable ASCII alone. The command hashes each with PBKDF2-HMAC-SHA-256 at 600,000 iterations, so only the hashes reach Parameter Store. The commands hold each secret and password hash in their own memory and send it only inside a request, in its body or its Authorization header, so it stays out of argv, the environment, shell history, and local disk.

Commit the edited settings, then create this repository's, the website's, the six projects', and signed-go-build's CodeCommit repositories and push `main` to each before you provision. `./vm-resources create-codecommit-repositories` creates the ones that are missing, outside the stack, so deleting the stack leaves them. A push before the stack exists starts no build.

`./vm-resources create-codecommit-repositories` and the `git` commands that push this repository are in the [Quickstart](../README.md#quickstart). In the website's and each project's checkout, run its `git` commands with that repository's CodeCommit name in place of `sealed-Go-Linux`. They give `origin` two push URLs, so one `git push` updates GitHub and CodeCommit. The first `set-url` keeps the GitHub URL as a push URL, because a configured push URL replaces the fetch URL for pushes. Each push to CodeCommit runs the credential helper through the machine's own AWS CLI.

To publish releases, create a GitHub fine-grained personal access token whose only access is read and write on the contents of the `GITHUB_REPOSITORY` repository, and run `./vm-resources set-github-token`, which reads it without echoing it and stores it as an encrypted parameter under `/sealed-go-linux-build/`. A rerun with the same token changes nothing, and `deprovision` deletes the parameter. Run the command again before the token expires, because a build whose token GitHub refuses ends with that error after it has published its image.

Each build tests its release on a VM before it publishes it (see [Release Test](architecture.md)), and `provision` requires what the test takes (see [Provision the VM](#3-provision-the-vm)):
1. Add `RELEASE_TEST_DOMAIN` to `settings.json`, set to a domain that the test may name, apart from the deployment's domains, and push that commit with the others. The test reaches the VM by its address and its tailnet names, so the domain can stay without DNS records.
2. Set up a tailnet apart from the deployment's with the settings, Services, approvals, and grants that the deployment's tailnet takes above.
3. Create two auth keys in that tailnet, each reusable, pre-approved, and tagged `tag:sealed-go-linux-vm`, and make one of them ephemeral too. Run `./vm-resources set-release-test-tailscale-key` for the non-ephemeral auth key and `./vm-resources set-release-test-ephemeral-tailscale-key` for the ephemeral one. The commands store them as encrypted parameters under `/sealed-go-linux-build/`. Create both keys again and rerun both commands before the keys expire, at most 90 days after their creation.

## 2. Publish the First Builder

```bash
./vm-resources provision
```
The first `provision` creates the keys, the builder bucket, and the rest of the stack, starts a publisher instance, and stops before it asks for a secret. The instance compiles the builder from upstream's signed sources, then signs and records it (see [Builder Publishing](architecture.md)). Go on once Parameter Store holds the builder's digest.

## 3. Provision the VM

```bash
./vm-resources provision
```
The command runs while no VM exists. It creates the signing keys, the stack, the DNS records, and the VM's parameters, waits for a VM AMI, and creates the VM from it. A rerun after a run that stopped finishes that run, and makes no secret again while a stored one still holds: each password hash while the typed password matches it, the DKIM key while Parameter Store records its public half, the SES access key while Parameter Store records its ID, and the `solomail` deSEC token while its scope holds.

Each secret enters `pending-secrets` before the parameter that records its public half or ID. While no VM exists, a recorded parameter without its pending secret therefore describes a VM that is gone, and the command stops and names `deprovision`. A run with a VM waits for the first boot to store the boot secrets when the Tailscale auth key is still pending, and otherwise changes nothing and names the commands that change a running deployment (see [FAQ](faq.md)).

`provision` also deploys `infrastructure.yaml` as the `sealed-go-linux` CloudFormation stack, which holds the deployment's other resources: the build, test, and publisher instances' launch templates, the build and publisher state machines and their rules (see [Tests](architecture.md)), four buckets, the IAM roles, the `sealed-go-linux-build` and `sealed-go-linux-vm` security groups, a precision time placement group (see [Clock](hardening.md#host)), and a network interface. The `sealed-go-linux-build-logs-<ACCOUNT_ID>` bucket holds the build log, the `sealed-go-linux-build-rpms-<ACCOUNT_ID>` bucket holds the built kernel trees and the compiled Go programs, and the `sealed-go-linux-releases-<ACCOUNT_ID>` bucket holds the releases. The `sealed-go-linux-build` security group admits nothing inbound to the build instances and only TCP 80 and 443 outbound. The `sealed-go-linux-vm` security group admits TCP 80, 443, and 25, and UDP 41641 for Tailscale. Each VM attaches the network interface, which holds the `sealed-go-linux-ip` address.

Each role grants only what its holder does. The build instances' role clones this repository's, the website's, the six projects', and signed-go-build's CodeCommit repositories, reads the build's parameters and the public halves of the PCR, image, RPM cache, and builder keys, fetches the builder, signs with the four keys, reads and adds entries in the RPM bucket, publishes releases, replaces the VM AMI, terminates older build instances, and uploads the build log. It snapshots only a build instance's volume, and it registers, deregisters, and deletes only an AMI and a snapshot that have the VM AMI's name as their `Name` tag. The state machine's role launches a build instance only from the `sealed-go-linux-build` launch template and only from an AMI of Fedora's account. The publisher instances' role clones this repository's, confined's, and signed-go-build's CodeCommit repositories, writes to the builder bucket, signs with the builder key, records the builder's digest, and uploads its log. The test instances' role holds only what [Tests](architecture.md) names. The VM's instance role reads its own parameters and the releases.

KMS creates each of the four keys whose alias is missing: `alias/sealed-go-linux-secureboot`, `alias/sealed-go-linux-pcr`, `alias/sealed-go-linux-image`, and `alias/sealed-go-linux-rpm-cache`. It also creates the builder key, `alias/sealed-go-linux-builder`. The command takes a key that already carries an alias only when KMS made its key material, it is a single-Region key, and its type and usage are the ones the command would create, and it stops otherwise. When the `secureboot-certificate` parameter is missing, the command creates the Secure Boot certificate around the Secure Boot key's public half and signs it with a key it discards, because the firmware matches the certificate itself. Later runs reuse every key.

`provision` stops before it asks for a secret when one of this repository's, the website's, the six projects', and signed-go-build's CodeCommit repositories has no `main` branch, when the `sealed-go-linux-ip` address is missing, when the release test lacks its domain or auth key, or while no builder is published. While no VM AMI exists and no build is running, or when it made a new Secure Boot certificate, it starts a build. It waits for the VM AMI before creating the VM and stops if a build it saw ends without one. Before the build instance appears, the command uses `states:DescribeExecution` on the execution it started. If the execution fails, the command reports its ARN and status.

Every run sets these records through deSEC's API before it creates the VM, and writes only the ones whose values differ. Each write replaces the whole record list of its name and type, so no stale value stays beside a new one. An SPF write replaces only the `v=spf1` value of its TXT set, which keeps its other values, such as site verifications.
- The A records of `<DOMAIN>`, `mail.<DOMAIN>`, `mta-sts.<DOMAIN>`, every `WEBSITE_ALIAS_DOMAINS` domain, and `mta-sts.` under every `MAIL_ALIAS_DOMAINS` domain hold the `sealed-go-linux-ip` address.
- A PGP public key in the repository adds records of its own (see [How do I publish my PGP key?](faq.md#how-do-i-publish-my-pgp-key)).
- CAA records let only Let's Encrypt issue certificates for those names, through the HTTP-01 and TLS-ALPN-01 challenges that Caddy answers, and for `mail.<DOMAIN>` through the DNS-01 challenges that SoloMail answers.
- `<DOMAIN>` and every `MAIL_ALIAS_DOMAINS` domain each get an MX record naming `mail.<DOMAIN>`.
- `<DOMAIN>` gets the DKIM key's public half at `mail._domainkey.<DOMAIN>` and the SPF value `v=spf1 include:amazonses.com -all`, which names SES's servers as the domain's only senders.
- Every `MAIL_ALIAS_DOMAINS` domain gets `v=spf1 -all`, so it receives mail and authorizes no sender.
- Every `WEBSITE_ALIAS_DOMAINS` domain outside `MAIL_ALIAS_DOMAINS` gets a null MX and `v=spf1 -all`, so it refuses mail and authorizes no sender.
- `<DOMAIN>` and every `MAIL_ALIAS_DOMAINS` domain each get an `_mta-sts` TXT record whose id hashes the MTA-STS policy that `MTA_STS_MODE` and `MTA_STS_MAX_AGE` define, so senders fetch the policy again whenever it changes. Caddy serves the policy under every `mta-sts.` name, and its `mx` line names `mail.<DOMAIN>`.
- The command deletes the `_25._tcp.mail.<DOMAIN>` TLSA record, because the new VM's SoloMail makes a new certificate key.

SoloMail obtains its certificate for `mail.<DOMAIN>` from Let's Encrypt through DNS-01 and publishes the `_25._tcp.mail.<DOMAIN>` TLSA record of that certificate's key for DANE. It writes both through a deSEC token named `solomail`, which `provision` creates with the token-management token and sends through `pending-secrets`. The token's policies deny every record but the TXT set at `_acme-challenge.mail.<DOMAIN>` and the TLSA set at `_25._tcp.mail.<DOMAIN>`, and deSEC accepts it only from the `sealed-go-linux-ip` address. Parameter Store records the token's ID, and a run makes a new token when Parameter Store records no ID, deSEC lacks that token, or the token's policies or address differ.

The commands leave `_dmarc` and `_smtp._tls` records alone, so DMARC and TLS reports keep going to the addresses those records name.

## 4. Verify the First Boot

After it creates the VM, `provision` waits until the VM's console output shows `boot-configuration: stored boot request` with the token of this run, and then removes `pending-secrets`. A command that reboots the running VM to store a new secret adds a new token and waits for it the same way. `./vm-resources remove-boot-secrets` removes `pending-secrets` once the console shows the token, and names the command to run again while it does not. If a wait does not end, see [FAQ](faq.md#what-if-a-command-keeps-waiting-for-a-boot).

The VM then appears as `sealed-go-linux-vm` in the Tailscale admin console, and as the host of each Service. Tailscale turns off key expiry for a tagged machine. Connect as [Access](access.md) describes.
