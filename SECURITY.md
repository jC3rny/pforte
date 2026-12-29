# Security policy

## Reporting a vulnerability

Report it privately on GitHub: open the [Security tab](https://github.com/jC3rny/pforte/security) of this repository and choose "Report a vulnerability". Please do not open a public issue or pull request for it. There is no other channel.

Describe the version (`pfortectl version`), the macOS version, what an attacker needs to have and what they gain. Leave real addresses and host names out. This is a project of one person without guaranteed response times.

## Supported versions

Only the latest release gets fixes. As long as there is no release, that is the `main` branch.

## Trust boundaries

`pfortectl` runs as root. The boundary that matters is between it and everything that a normal user can change.

| What | Trusted | How it is handled |
|---|---|---|
| The user's draft | no | Read only by `check` and by an explicit `apply`. `apply` accepts a regular file, not a link, of at most 1 MiB that belongs to root or to the user behind `sudo`. It is decoded strictly, and pf gets only text made from checked values. With `--sha256`, which the UI always passes, it must be the content that the user has reviewed |
| `/etc/pforte` | yes | Must belong to root and not be writable by group or others, with all directories above it. Readable by everyone, so do not put secrets into names or notes. Rules are still validated and rendered again before they are loaded |
| `/var/run/pforte` | yes | The same checks on the directory and its files, and readable only by root. It holds the lock, the pf token and what a rollback restores. Only the directory itself is checked: on macOS `/var/run` above it is writable by the group `daemon`, see the [limitations](README.md#limitations) |
| The input of `apply` | no, until the question | Everything that was typed or sent before the question is discarded. An input that cannot be discarded, or that does not stop, confirms nothing |
| DNS answers | no, but they decide which addresses a rule covers | `apply` and `refresh` accept only valid addresses, but not only the right ones. The owner of a name, or whoever can change the answers on the way, decides which addresses a rule with that name covers. After `apply` a wrong answer is rolled back unless you confirm. `refresh` has no confirmation and no rollback, it only prints what changed. Use addresses instead of names in every rule that keeps you connected |
| The helper itself | yes | Before every root command but `install`, `pfortectl` checks that its own file and all directories above it belong to root and are not writable by group or others. `install` makes the same check for the places it writes to |
| Output of `pfctl` and names of other anchors | no | Treated as text of other software. Control characters are removed before it is shown |
| Whoever may use `sudo` | yes | Can change the firewall without pforte anyway |

The self-check does not look at access control lists.

## What is a vulnerability

- A user without `sudo` rights, or a process of theirs, changes the firewall or gains root through `pfortectl`, its files or the LaunchDaemon.
- A draft makes pf load something that the rule model does not allow, or changes anything outside the anchor `com.apple/900.pforte`.
- `apply` loads other content than the hash names.
- The helper accepts a program, a directory or confirmed rules that others can change by owner or mode.
- Unconfirmed rules are saved as confirmed, or stay active although one of the two processes of an apply still runs and pf accepts the previous rules.
- Text from a file, from `pfctl` or from another anchor controls the terminal.
- The release workflow can be made to publish something that was not built from the tag.

## What is not

- Anything that needs root or the user's `sudo` password first. That includes a process of the user that uses a `sudo` session which is still valid, or replaces the `pforte` binary of the user.
- The [documented limitations](README.md#limitations), for example a `pass` rule that bypasses a VPN kill switch, open connections that continue, or unconfirmed rules that stay loaded when both processes of an apply were killed by root.
- A process of root or of the group `daemon` that renames `/var/run/pforte`.
- DNS answers that change which addresses a rule with a host name covers.
- Permissions given through an access control list by an administrator.
- The missing Developer ID signature and notarization. Verify a download with the attestation, see the [README](README.md#from-a-release).
