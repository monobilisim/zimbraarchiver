# [![Contributors][contributors-shield]][contributors-url]
[![Forks][forks-shield]][forks-url]
[![Stargazers][stars-shield]][stars-url]
[![Issues][issues-shield]][issues-url]
[![GPL License][license-shield]][license-url]

<div align="center"> 
<a href="https://mono.tr/">
  <img src="https://r2.mono.tr/logo/Mono-Logo.svg" width="340"/>
</a>

<h2 align="center">zimbraArchiver</h2>
<b>zimbraArchiver</b> is a small Go tool that archives old messages in a Zimbra (IMAP) mailbox by moving them into per-year folders (e.g. <code>2023</code>, <code>2024</code>) and removing them from the inbox. It authenticates via admin impersonation, so it can be run against any mailbox on the server without needing the end user's password.
</div>

---

## Table of Contents

- [Table of Contents](#table-of-contents)
- [How it works](#how-it-works)
- [Usage](#usage)
- [Building](#building)
- [License](#license)

---

## How it works

1. Connects to the given IMAP server (TLS first, falling back to `STARTTLS`; it refuses to continue without encryption).
2. Authenticates as the target user via SASL `PLAIN` impersonation, using an admin account's credentials.
3. Checks that the server supports `UIDPLUS` (needed for `UID EXPUNGE`) and refuses to run otherwise.
4. Selects the target folder (`INBOX` by default) and searches for all messages dated before January 1st of the current year, skipping messages already flagged as deleted.
5. Fetches each message's internal date to determine which year it belongs to.
6. For each year, makes sure a folder named after it exists (creating it if needed) and subscribes to it so that mail clients show it. If the folder cannot be created or used, the tool stops before touching any message for that year.
7. In batches, copies the messages into the year folder, flags the originals as deleted and removes exactly those messages with `UID EXPUNGE`. Other messages in the source folder, including ones the user had already flagged as deleted, are left untouched.

Run with `-dry-run` first to see how many messages would be moved to each year without changing anything.

---

## Usage

Build or download the `zimbraArchiver` binary, then run it with the required flags:

```bash
./zimbraArchiver -server mail.example.com:993 -username user@domain.com -admin admin@domain.com -password 'adminpass'
```

### Flags

| Flag        | Default | Description                                                  |
|-------------|---------|----------------------------------------------------------------|
| `-server`   | *(required)* | IMAP server address, e.g. `mail.example.com:993`          |
| `-username` | *(required)* | Target user's email address                              |
| `-admin`    | *(required)* | Admin username used to impersonate the target user       |
| `-password` | *(required)* | Admin password                                            |
| `-inbox`    | `INBOX` | Name of the folder to archive messages from                   |
| `-batch`    | `500`   | Number of messages to fetch/copy per batch                    |
| `-limit`    | `0`     | Limit the number of messages processed (`0` = no limit)       |
| `-dry-run`  | `false` | Only report what would be archived; change nothing            |

> **Note:** the tool connects with certificate verification disabled (`InsecureSkipVerify`), which is convenient for internal Zimbra servers using self-signed certificates. Make sure you trust the network path to the server before running it.

> The tool never sends credentials over an unencrypted connection: if the TLS connection fails and the server does not offer `STARTTLS`, it stops with an error. Use the TLS port (usually `993`), or a plain port (usually `143`) on a server that supports `STARTTLS`.

---

## Building

To build the binary:

```bash
go build -o bin/zimbraArchiver .
```

The resulting binary will be in the `bin` folder.

---

## License

zimbraArchiver is licensed under GPL-3.0-only. See [LICENSE](LICENSE) file for details.

[contributors-shield]: https://img.shields.io/github/contributors/monobilisim/zimbraarchiver.svg?style=for-the-badge
[contributors-url]: https://github.com/monobilisim/zimbraarchiver/graphs/contributors
[forks-shield]: https://img.shields.io/github/forks/monobilisim/zimbraarchiver.svg?style=for-the-badge
[forks-url]: https://github.com/monobilisim/zimbraarchiver/network/members
[stars-shield]: https://img.shields.io/github/stars/monobilisim/zimbraarchiver.svg?style=for-the-badge
[stars-url]: https://github.com/monobilisim/zimbraarchiver/stargazers
[issues-shield]: https://img.shields.io/github/issues/monobilisim/zimbraarchiver.svg?style=for-the-badge
[issues-url]: https://github.com/monobilisim/zimbraarchiver/issues
[license-shield]: https://img.shields.io/github/license/monobilisim/zimbraarchiver.svg?style=for-the-badge
[license-url]: https://github.com/monobilisim/zimbraarchiver/blob/main/LICENSE
