# Security policy

## Reporting a vulnerability

Please do not open a public issue. Report it privately through GitHub:
**Security → Report a vulnerability** on
[the repository](https://github.com/veloql/veloql/security/advisories/new).

Include what an attacker could do, the steps to reproduce it, and the VeloQL
version (`veloql -licenses` names the embedded Neovim; the release tag names
VeloQL). You should hear back within a week. We will agree on a disclosure
date with you, and credit you in the advisory unless you prefer otherwise.

## Supported versions

Fixes go into the latest release. There are no long-term support branches.

## Scope

VeloQL runs locally and sends requests only to the endpoints you configure.
Problems we want to hear about include:

- credentials (headers, environment values) written somewhere other than the
  session directory and `environments.jsonc`, or included in logs, cURL
  exports or request history where the docs say they are not;
- a response, schema or session file that makes VeloQL or its embedded Neovim
  run code or write outside its own directories;
- release archives that don't match `checksums.txt`, or binaries that differ
  from what the tagged source builds.

Credentials in `environments.jsonc` are stored in plain text by design.
Protect that file as you would any other file holding secrets.
