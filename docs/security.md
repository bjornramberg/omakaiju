# Security

## The releases are signed

Every release since v0.13.0 carries a signature over its checksum file, and
the installer checks that signature before it installs anything. The checksum
file comes from the same place as the binary, so on its own it proves only
that the download arrived intact; the signature is what says the release is
ours. A release that was tampered with — even one that serves a checksum
file matching its tampered binary — is refused.

The public key is pinned in the installer script itself, so the trust does
not depend on the server that served the files. It is also published as
[`RELEASE_KEY.pub.pem`](../RELEASE_KEY.pub.pem), so it can be compared against
another copy of it. The private key lives in the repository's secrets and
never leaves the release workflow.

The step-by-step install and manual verification commands are in [Install](install.md).

## The debug log is private and bounded

`OMAKAIJU_DEBUG_LOG` is opt-in and off by default. When set, it names a file
that receives the full error chain from failing background commands. The file
is created with mode `0600`, is opened without following a symlink, and stops
growing at 1 MiB. A log left behind by an older version is tightened to `0600`
the next time it is written.

Put the log in a directory only you can write to. The file itself is private,
but a directory that other users can modify still lets them replace it before
the app opens it, and its paths and failure details are not safe to expose on
a shared host.
