# Access

The VM's mail, calendar, contact, file, and key-value services answer only machines of your tailnet. Each server is a [Tailscale Service](https://tailscale.com/kb/1552/tailscale-services) with its own MagicDNS name. Install Tailscale on each device and sign it in to the tailnet. The tailnet's access rules decide which machines reach which of these names and ports:

| Name | Port | Serves | TLS ends in |
| --- | --- | --- | --- |
| `solomail.<TAILNET>.ts.net` | 993 | IMAP | `tailscaled` |
| `solomail.<TAILNET>.ts.net` | 465 | Submission | `tailscaled` |
| `david.<TAILNET>.ts.net` | 443 | CalDAV, CardDAV, and WebDAV | `tailscaled` |
| `gologdb.<TAILNET>.ts.net` | 7001 | gologdb | gologdb |

Every certificate comes from Let's Encrypt through Tailscale, so clients trust it as they are.

**Mail**: Log in as `MAIL_USER` with the mail password. Configure a mail client with the server `solomail.<TAILNET>.ts.net`, with IMAP on 993 and SMTP submission on 465, both with TLS. The client saves its own copy of each sent message in `Sent`. Moving a message into or out of `Junk` trains solomail's spam filter.

**Calendars and contacts**: Give a CalDAV or CardDAV client the address `https://david.<TAILNET>.ts.net/`, the user name `MAIL_USER`, and the mail password.

**Files**: david serves a tree of files under `/files/`. Configure two `rclone` remotes:

- The `david-webdav` remote has `type = webdav`, `vendor = other`, and `url = https://david.<TAILNET>.ts.net/files`, and it uses `MAIL_USER` and the mail password.
- The `webdav` remote has `type = crypt` and `remote = david-webdav:`, and it uses the password and the salt password (`password2`) that `rclone config` prompts for. Crypt encrypts each file's contents and name before the upload, and only these two passwords decrypt them, so keep a copy of both off the device that runs rclone.

Then access it via:
```bash
rclone ls webdav:
```

david stores each file with the time of its upload, and `vendor = other` makes rclone compare sizes only. An encrypted file's size follows from its plaintext size, so a sync through crypt uploads an edit that changes a file's size and skips one that keeps it the same.

**gologdb**: A project is a set of keys of its own, with its own password. Create a project's credential with the administrative password. The [Python client](https://github.com/varuniyer/GoLogDB) speaks TLS when it receives the certificate authorities to trust, so pass it the system's bundle:
```python
import getpass
import ssl

import gologdb

name = "gologdb.<TAILNET>.ts.net"
authorities = ssl.get_default_verify_paths().cafile
with gologdb.Client(name, 7001, "admin", getpass.getpass("Administrative password: "), ca_file=authorities) as admin:
    admin.set_credential("example", getpass.getpass("New password of example: "))
```
The project then connects with its own name and password. A machine that runs a job reaches gologdb by joining the tailnet, and the tailnet's access rules can limit it to `svc:gologdb`.
