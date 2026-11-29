# Security

## Reporting a vulnerability

Please report security problems privately, through [GitHub's private vulnerability reporting](../../security/advisories/new) on this repository, not in a public issue. Say what you found, how to reproduce it and what an attacker could do with it. You'll get an answer within a week.

## Supported versions

Only the latest release gets security fixes.

## What Lodger protects, and what it doesn't

Lodger runs on your own computer and acts with your cloud credentials. It is built to keep those credentials from being used by:

- **web pages you visit while it runs**: it only answers on its own host name, refuses writes from other sites, can't be framed and loads nothing from elsewhere;
- **other programs and users on the same computer**: its API needs the token from the link it prints at start;
- **other members of your group**: names and settings on their machines are shown as text, and the SSH command is only built from a plain login name and a plain IP address.

It doesn't protect against someone who can read your files (your cloud credentials and the token are files in your home folder) or who controls your browser. Lodger serves plain http and is meant for localhost; over a network, put it behind something that adds TLS.

Releases from v0.2.1 on are signed; see the README for how to verify a download.
