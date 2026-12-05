# Agent Note: Desktop security review remediation

Status: implemented

## Problem

The v0.9.2 desktop review found that support diagnostics could disclose private profile material and credentials, LAN phone pairing reused a transportable secret over HTTP, and remote updater redirects could downgrade HTTPS.

## Decision

The desktop diagnostic archive is built from fixed metadata fields and typed status summaries. It does not serialize UI identity, session, configuration, runtime-status, or log objects. The LAN listener binds only to a selected private IPv4 address and requires a configured server certificate whose SAN covers that address. Pairing uses a five-minute single-use code exchanged by POST for an independent Secure, HttpOnly, SameSite=Strict cookie. Device sessions have independent public revocation IDs and expire after 24 hours.

Pairing and action POST handlers check browser origin metadata before consuming a code, recording session activity, or forwarding an action. A supplied Origin must match the listener's HTTPS origin, including its port. Sec-Fetch-Site permits same-origin, none, or an absent header. This blocks requests from a separate local port, which can otherwise share the same site and send session cookies. Clients with no browser origin metadata remain supported. The pairing page reports network and server errors and restores its button for retries. Desktop controls show consumed codes, empty device lists, failed status requests, and clipboard failures explicitly.

Every remote updater redirect is checked. HTTPS cannot redirect to HTTP. Remote manifests require an Ed25519 signature from a build-configured public key, then their signed SHA-256 continues to authenticate the installer bytes. Missing or malformed hashes and versions, including overflowing numeric version components, fail before an update is offered. Builds without that key reject remote updates. Local manifest files remain available for the offline development path. Installer downloads use an exclusive random temporary executable path and clean up failed downloads.

Inno uninstallation removes its tracked program files and empty directories. `UninstallLogMode=overwrite` replaces the old uninstall log during an upgrade, removing legacy recursive directory-deletion records. The Inno cleanup entry uses `--uninstall-inno` so the client performs runtime cleanup while Inno owns program-file removal. Standalone native cleanup never invokes an existing `unins000.exe`, because its paired historical log may still contain a recursive directory-deletion rule. It deletes only the current executable and its known temporary/backup files, icon, bootstrap script, and named legacy Inno artifacts. It removes directories only when empty. Unknown files, historical files outside this allowlist, and nonempty directories remain. Locked allowlisted files may remain after bounded retries.

## Alternatives considered

- Keeping the old diagnostic files and extending line-oriented secret redaction would preserve more logs, but arbitrary header names, nested values, and free-form text cannot be safely covered by a field-name matcher.
- Generating a private CA inside the desktop application would simplify first use, but would require the desktop app to retain a CA signing key. The listener instead loads a server certificate issued by a CA the phone already trusts.
- Allowing HTTPS-to-loopback-HTTP redirects could preserve a local proxy workflow, but it would weaken the transport rule at the redirect boundary. Local HTTP remains supported only when it is the original loopback source.
- Appending the previous Inno uninstall log would retain tracking of files installed by older releases. A real old-to-new upgrade reproduced deletion of an unrelated sentinel through the retained recursive-delete record. Replacing the log removes that record. Delegating standalone cleanup to a pre-existing Inno uninstaller was also rejected because its historical log could still carry recursive deletion instructions. Older program files omitted from the current installer can remain after uninstallation.

## Consequences

The diagnostic archive has less troubleshooting detail and requires inspecting live logs locally. LAN phone access requires one-time certificate provisioning and phone trust configuration. Remote updates remain disabled for builds that lack a publisher public key, and signed release assets require the corresponding private signing key outside the source tree.

Targeted tests cover synthetic diagnostic archives, LAN one-time pairing and revocation, trusted certificate hostname checks, same-site cross-port request rejection, updater downgrade rejection, signature tampering, signed HTTP loopback manifests, malformed manifests, and installer cleanup. A prior full native Windows `go test -count=1 ./...` run passed in 48.266 seconds on a clean LF checkout. Integration cases that require the unavailable `/root/nyairo-v051` backend or helper environment files were skipped, so that result covers the runnable suite. Real phone certificate trust, pairing, and revocation remain unverified on iOS and Android.

The earlier combined selection of 14 top-level Go tests and their subcases passed in 2.830 seconds on the LF checkout. Native Windows `go build -ldflags '-H=windowsgui -s -w' -o nyairo.exe .` and Inno Setup 6 `ISCC.exe /Qp installer.iss` passed in a temporary build tree. After the additional SQLite, browser, and installer work, a full runnable suite passed in 40.448 seconds on the LF checkout.

Installed Chrome headless checks exercise the actual desktop LAN script, diagnostic export handler, and inline pairing-page script against simulated network and clipboard responses. They cover selected-interface actions, CSRF headers, pairing-code regeneration, individual revocation, pending-request controls, request and clipboard errors, and retry feedback. Desktop inline scripts and the Japanese generated documentation parse successfully. These checks verify browser interactions with mocked services.

An opt-in `TestV05LanRealChromeSecurity` also runs the actual HTTPS listener and pairing page in an isolated Chrome profile. The browser stores a Secure, HttpOnly, SameSite=Strict cookie, reads authenticated near-term state, submits one permitted action to a synthetic upstream, receives HTTP 403 for a same-site cross-port write carrying its cookie, and loses access after device revocation. Independent verification passed in 16.117 seconds. Chrome accepts only the temporary certificate's SPKI for that process. Physical LAN behavior, phone CA trust, and real upstream world behavior remain unverified.

`TestDiagnosticExportWithRealSQLiteHistory` creates a real synthetic SQLite conversation database. The product's history and session query scripts read its automatic title and message preview through native Python. The secured diagnostic route then exports exactly the three allowed archive members with typed metadata. Synthetic chat, identity, configuration, authorization-header, runtime-state, and log canaries stay outside the archive. A directory-obstruction case exercises export failure reporting. WSL query transport remains outside this test.

An isolated Inno fixture with a separate AppId, application name, registry key, and temporary installation directory passed install, reinstall, uninstall, and old-to-new upgrade. The original recursive rule reproduced sentinel loss. The fixed upgrade preserved the sentinel and removed the fixture registry keys. The fixture replaces the client runtime-cleanup hook with a marker executable and bypasses WSL preflight. Actual production HKCU cleanup and gateway shutdown remain unverified. Fixture processes and installation roots were removed after verification.

The native cleanup helper was then tested in real hidden PowerShell against an isolated temporary directory. It removed the allowlisted current and legacy installer files, preserved unrelated root and nested sentinels, preserved a nonempty `dist` directory, removed empty directories, and rejected unsafe and source-code directories. Paths containing Unicode, quotes, brackets, and `&` succeeded. A fake legacy `unins000.exe` was treated as an ordinary allowlisted file and was never launched. Locked-file retry exhaustion and reparse-point race conditions are not covered by this test.
