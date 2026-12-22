# Post-Quantum Cryptography

Anyone who records encrypted traffic today can read it once a quantum computer breaks the key exchange that protected it. The deployment's TLS endpoints offer X25519MLKEM768, a hybrid of X25519 and the post-quantum ML-KEM. A connection uses that hybrid only if both endpoints support it. A signature matters only while someone verifies it, so the signatures stay classical.

- **Tailnet**: Tailscale's handshake adds ML-KEM-768 from release 1.106 on, and the build takes only such releases (see [Tailscale](architecture.md)). Keep your devices on those releases too.
- **Tailnet TLS**: `tailscaled` ends TLS for IMAP, submission, and david, and gologdb ends its own, all with Go's TLS library, which offers X25519MLKEM768 by default.
- **Mail from the internet**: solomail ends the TLS of port 25 with Go's TLS library, so a sender that offers X25519MLKEM768 gets it.
- **Caddy**: Caddy offers X25519MLKEM768 first by default (Caddy 2.11.9's source), and the `Caddyfile` keeps that default.
- **Secret Delivery**: The `vm-resources` commands send pending secrets to Parameter Store through the AWS SDK for Go, and the VM reads them through curl and Fedora's OpenSSL. Each offers the X25519MLKEM768 hybrid key exchange first, and each negotiated it with Parameter Store (2026-12-06).
- **Relay**: SES's SMTP interface negotiated X25519MLKEM768 with OpenSSL 4.0.4's `s_client` over TLS 1.3 (2026-12-21). SES then delivers each message to its recipient's server over SMTP. `./vm-resources change-relay-password` replaces the password (see [How do I change the relay password?](faq.md#how-do-i-change-the-relay-password)).
- **Signatures**: The Secure Boot, PCR, and DKIM keys are RSA-2048. The image key, the RPM cache key, and solomail's ACME account and certificate keys are P-256, and Let's Encrypt signs its certificates with RSA or elliptic-curve keys. A quantum computer that breaks one of them later can forge new signatures, but it decrypts no recorded traffic. Replacing the Secure Boot, PCR, and image keys takes a reprovision (see [How do I rotate the signing keys?](faq.md#how-do-i-rotate-the-signing-keys)).
