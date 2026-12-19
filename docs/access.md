# Access

`wireguard-up.sh` gives the VM's `wg0` interface the tunnel address `10.0.0.1`, and `wireguard-sync` applies its key, port, and peers every minute: each device in the `wireguard-devices` parameter, and each job that a project's view admits. Devices reach PostgreSQL on 5432, and Stalwart on 993 for IMAP, 465 for submission, and 443 for JMAP, CalDAV, CardDAV, and WebDAV. Operator devices also reach Stalwart's SMTP listener on 25 (see [Tunnel](hardening.md#network) for the port rule and [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings) to add an operator device), and jobs reach PostgreSQL alone. Stalwart sees each peer's own tunnel address. Stalwart bans an address for an hour after 100 failed logins in a day, so a peer retrying a wrong password gets only its own address banned. Its bans for abuse, loitering, and port scans last an hour too, and each boot deletes the stored bans.

**Devices**: Each device makes its own key, whose private half never leaves it. On iOS and macOS, the WireGuard app creates a tunnel with a new key and shows its public half. On Linux, `wg genkey` makes one (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)). Each device also shares a preshared key with the VM, which `wg genpsk` makes (see [Tunnel](hardening.md#network)). Add a device with its public key and its preshared key on two lines of stdin, and `--operator` to give it an address that reaches port 25:
```bash
(umask 077; wg genpsk > ~/<NAME>.psk)
{ echo '<PUBLIC_KEY>'; cat ~/<NAME>.psk; } | ./vm-resources add-device <NAME>
```
The command prints the device's tunnel address, and a rerun prints the same address. `./vm-resources remove-device <NAME>` removes a device. The VM drops it at the next sync, within a minute, and deletes its stored preshared key at the next boot. The VM admits a device only once it holds the device's preshared key, which `add-device` sends through `pending-secrets` and the VM stores at its next boot. When a VM exists, `add-device` therefore reboots it while the device's preshared key is pending, and waits as [Verify PostgreSQL Access](deployment.md#3-verify-postgresql-access) describes.

In the device's tunnel, set the interface's address to the printed one, and add the VM as its one peer. Set the peer's endpoint to `<DOMAIN>:<WIREGUARD_PORT>`, where `<WIREGUARD_PORT>` is the value in `wireguard/wireguard-port.env`. Set its allowed IPs to `10.0.0.1/32`, so only the VM's traffic enters the tunnel. Set its preshared key from `~/<NAME>.psk`, which you then delete, and its public key to the one this command prints after you set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)):
```bash
aws ssm get-parameter --name /bootc-vm/wireguard-public-key --query Parameter.Value --output text
```
On Linux, `wg-quick up <NAME>` reads the same settings from `/etc/wireguard/<NAME>.conf`:
```ini
[Interface]
PrivateKey = <PRIVATE_KEY>
Address = <ADDRESS>

[Peer]
PublicKey = <VM_PUBLIC_KEY>
PresharedKey = <PRESHARED_KEY>
Endpoint = <DOMAIN>:<WIREGUARD_PORT>
AllowedIPs = 10.0.0.1/32
```

Every client names the VM `vm.<DOMAIN>`, whose public A record holds `10.0.0.1`. A router with DNS rebinding protection drops an answer that holds a private address, so on such a network set the tunnel's DNS server to a public resolver. Stalwart serves a Let's Encrypt certificate for the name, which devices trust as they are (see [Provision the VM](deployment.md#2-provision-the-vm)). PostgreSQL clients check PostgreSQL's certificate against the tunnel CA's certificate (see [Tunnel TLS](hardening.md#network)). After you set the region, save it as `tunnel-ca.crt` and copy that file to each device that runs a PostgreSQL client:
```bash
aws ssm get-parameter --name /bootc-vm/tunnel-ca-certificate --query Parameter.Value --output text > tunnel-ca.crt
```

**PostgreSQL**:
```bash
psql 'postgresql://experiments@vm.<DOMAIN>:5432/experiments?sslmode=verify-full&sslrootcert=tunnel-ca.crt&channel_binding=require'
```
`verify-full` checks the server's certificate against the tunnel CA and the host name, and `channel_binding=require` binds the SCRAM login to that TLS connection, so no intermediary can relay it. A libpq client takes the same three values from `PGSSLMODE`, `PGSSLROOTCERT`, and `PGCHANNELBINDING`. A client without the CA's certificate connects with `sslmode=require&channel_binding=require`, which still keeps an intermediary from relaying the login but lets a server that impersonates the VM collect a SCRAM exchange to test password guesses against.

**WebDAV**: Stalwart serves files under the mailbox. Configure two `rclone` remotes:

- The `stalwart-webdav` remote has `type = webdav`, `vendor = other`, and `url = https://vm.<DOMAIN>/dav/file/<MAIL_USER>@<DOMAIN>/`, and it uses `MAIL_USER` and the mail password.
- The `webdav` remote has `type = crypt` and `remote = stalwart-webdav:`, and it uses the password and the salt password (`password2`) that `rclone config` prompts for. Crypt encrypts each file's contents and name before the upload, and only these two passwords decrypt them, so keep a copy of both off the device that runs rclone.

Then access it via:
```bash
rclone ls webdav:
```

Stalwart replaces each upload's modification time with the upload time, and `vendor = other` makes rclone compare sizes only. An encrypted file's size follows from its plaintext size, so a sync through crypt uploads an edit that changes a file's size and skips one that keeps it the same.

**Mail, calendars, and contacts**: Log in as `MAIL_USER` with the mail password. Configure a mail client with the server `vm.<DOMAIN>`, with IMAP on 993 and SMTP submission on 465, both with TLS. CalDAV and CardDAV clients discover their collections from `https://vm.<DOMAIN>/`, and JMAP clients from `https://vm.<DOMAIN>/.well-known/jmap`. IMAP advertises that JMAP URL through `JMAPACCESS`, and JMAP offers EmailPush and Web Push with VAPID, which Stalwart signs with the VM's Web Push key (see [Provision the VM](deployment.md#2-provision-the-vm)). Stalwart limits the mailbox's size and each message's (see [Mail Bounds](hardening.md#services)).

**Jobs**: A project that runs jobs elsewhere lists them in a view of its own schema in the `experiments` database, and each job it lists joins the tunnel with its own key and address. As `experiments`, register the project's schema once, under a block from 1 to 255 that no other project holds:
```sql
INSERT INTO wireguard.project VALUES ('<SCHEMA>', <BLOCK>);
GRANT USAGE ON SCHEMA <SCHEMA> TO wireguard_sync;
GRANT SELECT ON <SCHEMA>.wireguard_peers TO wireguard_sync;
```
The view `<SCHEMA>.wireguard_peers` returns `job_number integer`, `public_key text`, and `preshared_key text`, one row for each job the project admits now, such as the jobs pending or running with a live lease. A job's address is `10.<BLOCK>.0.0` plus its job number, so at most 255 projects each admit at most 65,535 jobs. `wireguard-sync` reads every registered view through `wireguard.job_peers()`, which `postgres` owns, so a job leaves the tunnel within a minute of leaving its view while that query succeeds. It skips and logs a job number outside 1 to 65,535, a schema whose view it cannot read, a missing or malformed key or preshared key, and a key that another peer holds.

When the query fails, because PostgreSQL does not answer, a view runs past 15 seconds, or psql stops with an error, the sync keeps the jobs of the query's last answer. An admitted job then keeps its tunnel, and a job that left its view stays admitted until a query succeeds. A view that waits more than 5 seconds for a lock fails alone: the query answers without that project's jobs, which leave the tunnel until a later sync reads the view.

`experiments` holds `CREATEROLE`, so it creates each project's roles and holds power over them alone. Give each job a login role `VALID UNTIL` its deadline and with a `CONNECTION LIMIT`, because the server bounds temporary files for each session (see [PostgreSQL Bounds](hardening.md#services)), and grant each project role `CONNECT` on the `experiments` database, which the bootstrap revokes from `PUBLIC`. `pg_hba.conf` admits `experiments` from devices alone, `postgres` and `wireguard_sync` from no peer, and every other role from job blocks alone.

The submitter makes each job's key pair and preshared key and stores the public half and the preshared key where the view reads them. It puts the private key, the preshared key, and the role's password into a secret of that job alone, which it creates with the job and deletes at the job's cleanup. Grant the view to `wireguard_sync` alone, so no job role reads the preshared keys. A view's own functions run in the sync's session as `wireguard_sync`, which reads every registered view, so code in one project's view can read every project's keys. Every project schema is mine, so the sync trusts each view, and its guards cover a mistake in a view and a stolen job credential (see [Peer Sync](hardening.md#network)).

A job joins the tunnel with WireGuard's own tools, so it needs `CAP_NET_ADMIN` and a TUN device. `wireguard-go` creates the interface where the kernel module is absent, and `wg` applies a configuration whose `[Interface]` holds only the job's `PrivateKey` and whose one `[Peer]` is the VM, as in a device's configuration, with the job's preshared key. With `hostaddr`, libpq checks the certificate against `host` without resolving `vm.<DOMAIN>`:
```bash
wireguard-go wg0 && wg setconf wg0 <CONFIGURATION>
ip address add <ADDRESS>/32 dev wg0 && ip link set wg0 up && ip route add 10.0.0.1/32 dev wg0
psql 'host=vm.<DOMAIN> hostaddr=10.0.0.1 port=5432 dbname=experiments user=<ROLE> sslmode=verify-full sslrootcert=tunnel-ca.crt channel_binding=require'
```
