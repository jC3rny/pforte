# pforte - design

## Overview

pforte is a terminal UI for managing inbound and outbound rules of the macOS pf firewall. It owns one
pf anchor and never changes rules that belong to macOS or to other applications.

This document describes what is built and why. How to use it is in the [README](../README.md).

## Goals

1. Manage inbound and outbound rules from one screen: add, edit, reorder, enable, disable, delete.
2. Never lock the user out: a change that is not confirmed is rolled back.
3. Survive a reboot and a macOS update without editing `/etc/pf.conf`.
4. Run as little code as root as possible.

## Non-goals

- Rules per application. pforte filters by address, port and interface.
- NAT, port forwarding and traffic shaping.
- Editing rules of other anchors. They are shown read-only.
- Linux and BSD.

## Architecture

Two binaries, so that the code running as root cannot depend on the UI libraries:

| Binary | Runs as | Dependencies | Job |
|---|---|---|---|
| `pforte` | user, refuses root | Bubble Tea | edits the draft, shows state, calls `sudo pfortectl` |
| `pfortectl` | root | Go standard library only | validates, renders, loads, rolls back |

```
pforte (user) --> draft rules.json --> sudo pfortectl apply --> watchdog --> pfctl --> anchor
                                                                   |          com.apple/900.pforte
                                                                   |                      ^
                                                                   +--> /etc/pforte/      |
                                                                        (confirmed rules) |
LaunchDaemon (root) --> pfortectl boot --startup ---- reads /etc/pforte/ ---- pfctl ------+
```

- `pfortectl` accepts rules only in the model below, never raw pf syntax.
- `boot` and `refresh` read only `/etc/pforte/`. The user's draft is never read without an explicit
  `apply`, otherwise any process of the user could change the firewall at the next reboot.
- **Self-check.** Before every root command but `install`, `pfortectl` checks that its own file and
  `/etc/pforte`, with all directories above them, belong to root, are not writable by group or others,
  and that neither is a symbolic link. Otherwise it refuses and prints what to correct. ACLs are not
  checked.
- `/sbin/pfctl` and `/bin/launchctl` run by absolute path, without a shell, with a fixed environment, a
  limit of 10 seconds and bounded output. No flag or environment variable redirects a path.

### Packages

| Package | Job |
|---|---|
| `cmd/pforte`, `cmd/pfortectl` | arguments, exit codes |
| `internal/rules` | model, strict JSON, validation, difference, warnings, which rule covers which. Pure |
| `internal/render` | rules and resolved addresses to pf text. Pure |
| `internal/notice` | version, copyright and license notice |
| `internal/pf` | the only place that runs `pfctl` |
| `internal/helper/...` | the commands of `pfortectl`, one package per concern |
| `internal/helper/report` | types of `status --json` and `apply --json`, shared with the UI |
| `internal/ui` | table, views and windows. `ui/draft` owns the draft file, `ui/privileged` is the only place that runs `sudo` |

`internal/pf` puts the anchor of pforte in front of everything that changes rules or tables. No function
takes the name of an anchor to change, so the main ruleset and other anchors cannot be loaded or flushed
from the code. `pfctl -e`, `-d` and `-F all` are never used.

### Files

| Path | Owner, mode | Content |
|---|---|---|
| `~/.config/pforte/rules.json` | user, 0600 | draft. `XDG_CONFIG_HOME` is respected, `--draft` names another file |
| `/etc/pforte/` | root, 0755 | the directory below |
| `/etc/pforte/rules.json` | root, 0644 | last confirmed rules. Replacing this file is the moment of confirmation |
| `/etc/pforte/addresses.json` | root, 0644 | last known addresses of the host names, with the time of the lookup |
| `/etc/pforte/pforte.conf` | root, 0644 | rendered from the two above, with the names of the rules as comments, for people. Never read back as rules, never given to pf |
| `/var/run/pforte/` | root, 0700 | state until the next restart, see below |
| `/usr/local/libexec/pfortectl` | root, 0755 | privileged helper |
| `/Library/LaunchDaemons/io.github.jc3rny.pforte.plist` | root, 0644 | runs `pfortectl boot --startup` at startup |
| `/var/log/pforte.log` | written by launchd | output of the LaunchDaemon |

- JSON because the standard library reads it, so no third-party parser runs as root. JSON has no
  comments, so every rule has a `name` and a `note`.
- `/etc/pforte` is readable by everyone, because the UI compares the draft with the confirmed rules
  without root.
- All files are replaced in one step: written beside the target, synced, renamed. On a confirmation
  `addresses.json` comes first and still holds the addresses of the old rules, then `pforte.conf`, then
  `rules.json`. An interruption at any point leaves rules that can be loaded. When a replacement fails,
  the files before it get their old content back.
- `/var/run/pforte` holds the `lock`, the pf `token`, what was loaded (`loaded.json`), the running apply
  (`apply.json`, `previous.conf`), the end of the last one (`last-apply.json`) and the boot session it
  belongs to (`session`). State of another boot session is removed.

## Rule model

| Field | Values | Default |
|---|---|---|
| `id` | unique, 1 to 29 characters of `a-z`, `0-9`, `-`, not starting with `-`. Also the pf label | required |
| `name` | one line of visible characters, at most 60, never passed to pf. Not unique | empty |
| `direction` | `in`, `out` | required |
| `action` | `pass`, `block` | required |
| `state` | `enabled`, `disabled` | `enabled` |
| `protocol` | `any`, `tcp`, `udp`, `icmp` | `any` |
| `remote` | `any`, or a list of addresses, networks and host names | `any` |
| `ports` | list of ports and ranges, only for `tcp` and `udp` | all |
| `interface` | `any` or an interface name of at most 15 characters | `any` |
| `log` | `off`, `on` | `off` |
| `note` | one line of printable text, at most 200 characters, never passed to pf | empty |

`remote` is always the other side. `ports` is the local port for `in` and the remote port for `out`.
Limits: 1 MiB per file, 256 rules, 256 remotes and 32 ports per rule.

```json
{
  "version": 1,
  "rules": [
    {
      "id": "telemetry",
      "direction": "out",
      "action": "block",
      "protocol": "tcp",
      "remote": ["telemetry.example.com"],
      "ports": ["443"],
      "note": "no telemetry from this machine"
    },
    {
      "id": "a3f91c07",
      "name": "SSH from home",
      "direction": "in",
      "action": "pass",
      "protocol": "tcp",
      "remote": ["192.0.2.0/24"],
      "ports": ["22"],
      "interface": "en0"
    }
  ]
}
```

- **Decoding is strict.** Unknown and repeated fields, another `version`, empty lists, networks with host
  bits set, IPv6 zones and IPv4-mapped IPv6 addresses are errors. A mistyped IPv4 address is an error,
  not a host name to look up. All errors are reported at once, with rule and field, and never repeat
  unchecked content of the file.
- **`id` and `name`.** The id is for machines: the label and the table in pf, the counters, and what makes a
  rule the same one in a difference. It must be short, plain and constant, so the UI makes up 8 random hex
  digits and never asks for it. The name is for people, so it may have spaces and any script, and may
  change at any time. A rule without a name shows its id, so older files stay valid. In a sentence a name is
  in quotes, and when two rules have the same one, the id follows.
- **What a name may contain.** Letters, marks, digits, punctuation, symbols and the plain space. Not
  control, formatting and bidirectional characters, characters without a shape, and marks at the start: a
  name must look like what it is, in a terminal and beside other text.
- **Names never reach pf.** `Ruleset` in `internal/render` makes the text for `pfctl` and has no names,
  `Annotated` makes the text for `check` and `pforte.conf` and adds them as comments. Tests compare both.
- **Order matters:** the first matching rule wins. Every rule is rendered with `quick`.
- **Remote lists** become one pf table per rule, `r_` and the id. That way IPv4 and IPv6 mix in one rule.
- **`icmp`** becomes two pf rules, ICMP and ICMPv6, with the same label.
- **Host names** are entered in the table with all their A and AAAA addresses. pf itself knows only
  addresses.
- **Counters** per rule come from pf labels (`pfctl -s labels`), summed by label. The pf optimizer is off
  (`-o none`), because it may merge rules and with them their counters.
- **Rendering** writes only checked types and literals, so no unchecked text reaches pf. The same input
  gives the same output.
- **Warnings** for enabled rules: a rule that comes too late, `pass`, and `block` with protocol `any` or
  `icmp` and no remote. `check`, `apply` and the UI show them. They stop nothing and change nothing. A rule
  that comes too late has only that one warning, because the others would not be true.
- **A rule comes too late** when one enabled rule before it covers all that it matches: same direction, and
  protocol, interface, ports and remote of the first contain those of the second. Only what is certain
  counts. A host name is covered by no remote or by the same name, a network or range must be inside a
  single one of the other rule (ports that touch count as one range), and several rules together are not
  looked at. IPv4 does not cover IPv6.
- **What it says then.** "Never applies", with one exception: a `pass` rule takes of TCP only the packet that
  opens a connection (`flags S/SA`). A later `block` for TCP or any protocol still gets TCP packets of
  connections that pf does not know, so the warning says only that it blocks no new connection.

## Apply and rollback

Two processes share the work. The foreground process prepares everything and talks to the user. The
watchdog, a process in a session of its own, loads the rules, runs the countdown, and saves or rolls
back. It needs neither the terminal nor the foreground process, and ignores the signals that can be
ignored.

1. Read the draft: a regular file, not a link, that belongs to root or to the user behind `sudo`. With
   `--sha256` its hash must match, so what is loaded is what the UI showed. Check that old input can be
   discarded, see [The answer](#the-answer). If not, stop.
2. Validate it. Any invalid rule stops the apply.
3. Take the lock. Roll back an earlier apply that was lost.
4. Resolve the host names. One that does not resolve keeps its last known addresses, which is reported.
   If there are none, stop.
5. Render the rules and let `pfctl -n` parse them.
6. Take the snapshot and let `pfctl -n` parse it too. If pf would not take it back, stop. When only names
   or notes have changed, it can end here, see [Names and notes](#names-and-notes).
7. Write the job file and start the watchdog. Up to here nothing has changed in pf,
   except for the rollback in step 3.
8. The watchdog loads the rules, checks that pf shows them, enables pf if needed and starts the countdown
   of 30 seconds.
9. The foreground process discards all input so far, then asks the user to open a **new** connection and
   to type `yes`. The advice follows the enabled rules: to this machine for inbound ones, from it for
   outbound ones.
10. Confirmed: write the rules to `/etc/pforte/`, then end open connections where that is possible. In
    every other case: restore the snapshot.

### Snapshot

The snapshot is the live state of the anchor, not the confirmed rules: rules and tables as pf shows
them, whether pf was enabled, and whether pforte already had a reference to pf. An empty anchor is
restored to an empty one by flushing it.

`pfctl -E` enables pf and gives a token, a counted reference. pforte holds at most one. A rollback gives
it back only when this apply took it, and `off` always. If pf was enabled without a reference by someone
else and giving ours back would disable it, pforte keeps its own and says so. If pf was disabled and is
still enabled after the rollback, `apply` says that too. That happens when `pfctl -E` worked but its token
was lost, because `pfctl` failed after it or the watchdog died before it wrote the token down.

### Names and notes

A draft that differs from the confirmed rules only in names and notes changes nothing in pf. Loading it would
reset the counters, and a countdown would ask about rules that the user has confirmed before. So `apply` saves
it and ends, but only when all of this holds, after the lock is taken and with the snapshot of step 6:

- the confirmed files can be read, and no earlier apply had to be finished or rolled back just now,
- both sets render to the same bytes, the new one with the addresses that its host names have now,
- pf is enabled, pforte holds its reference, and the main ruleset evaluates `com.apple/*`,
- the anchor shows the rules that were recorded after the load of exactly this `rules.json`, and tables with
  exactly its addresses.

If one does not, or cannot be read, the usual way follows, with load, countdown and question. The files are
replaced by the same code and in the same order as after a confirmation, with the job file as the record for
the next command. The UI decides nothing here, it only says what will happen.

### The answer

Only what arrives after the question is an answer. A `yes` from before it proves nothing about the new
rules, so right before the question everything that is waiting is discarded:

- **Terminal:** the input queue is flushed, including a line without its Enter.
- **Anything else** (pipe, FIFO, socket, file): it is read until nothing has come for 100 ms. So tests and
  scripts can confirm, but only by writing the line after they have seen the question. A file never can.
- **An input that does not stop** within 2 seconds, as in `yes yes | pfortectl apply`, gives no answer.
  Before the load the apply stops there, before the question it rolls back. A program that writes more
  slowly than every 100 ms cannot be told from one that answers, so its next `yes` line counts.
- **More than one line at once** is no answer.
- **A flush that fails** stops the apply before the load and rolls it back after it.

Text that is still on its way over a slow connection arrives after the question and counts.

### Watchdog protocol

The watchdog is `pfortectl` itself with a hidden command that refuses to be started by hand. It inherits
the lock and three pipes:

| Pipe | Direction | Meaning |
|---|---|---|
| commands | to the watchdog | one line. Only exactly `commit` is consent. Another line, a line without its end and a closed pipe roll back |
| events | from the watchdog | JSON, one per line: `loaded`, `committed`, `finished` with the outcome, the reason and, if needed, the manual command |
| alive | nothing is written | held open by the watchdog and every `pfctl` it starts. Its end means that no late `pfctl` can change the anchor |

The lock is an `flock` that both processes and their `pfctl` hold. A second command that changes state
fails at once.

### Who rolls back

| What happens | What follows |
|---|---|
| no answer, another answer, ctrl-c, terminal closed | the watchdog rolls back |
| the UI ends, crashes or loses its terminal | the pipe to the foreground process closes, which is another answer |
| foreground process killed | the watchdog sees the closed pipe and rolls back at once |
| watchdog killed | the foreground process sees it, ends every remaining `pfctl` of the watchdog and rolls back |
| watchdog hangs for 3 minutes beyond the countdown | the foreground process kills it and rolls back |
| both killed | the rules stay until the next `apply`, `boot` or `refresh`, see [Limitations](#limitations) |
| both killed and the record of the apply is damaged | nothing can roll back. `apply`, `boot` and `refresh` stop with exit code 4 and name the full `off` command, `status` does too |
| restart | pf starts empty, the LaunchDaemon loads the confirmed rules |
| a restore fails | three attempts, then exit code 4 and the exact manual command, also kept for `status`. The same when `apply`, `boot` or `refresh` fails to roll back an earlier apply |

### Races, decided

- **Confirmation against the end of the countdown.** The watchdog decides alone, in one place. It looks at
  the clock after the answer has arrived, and a late answer is no answer.
- **Sleep.** The countdown compares the monotonic clock, which stands still during sleep, and the time of
  day. The one that went further counts, so a long sleep ends the countdown.
- **Slow load.** If loading takes longer than the countdown, the rules are rolled back without asking.
- **Death around the commit.** Replacing `rules.json` is the commit. Whoever takes over compares the file
  identity and the content with the job: replaced means confirmed, everything else is rolled back.
- **Death during the load.** The takeover kills the `pfctl` of the dead watchdog and waits for the end of
  the alive pipe, so a late load cannot follow the restore.
- **Draft changed after the review.** The hash differs and the apply stops.

### Open connections

pf passes the packets of an open connection without asking the rules, so a new `block` rule does not end
it. `pfctl -k` can, but only by address: it knows no port, protocol or interface. So after a
confirmation pforte ends connections only for a `block` rule that

- is enabled and has an explicit remote, protocol `any`, no ports and interface `any`,
- has no enabled `pass` rule for the same direction before it, and
- is new, differs in what it matches, or covers its remote only now. When the confirmed rules were not
  the loaded ones before, every rule counts as new.

`in` ends the connections that come from the remote, `out` those that go to the remote. For other new or
changed `block` rules, and for unchanged ones whose host names have new addresses, `apply` prints that open
connections may continue. New addresses of an unchanged rule end nothing. `refresh`, `boot` and a rollback never end connections.

pf keeps the table of a removed rule while a connection of that rule is open, and for some seconds after
`pfctl -k`. No loaded rule uses such a table, so it does not count when pforte compares the anchor with the
confirmed rules.

## Commands

| Command | Root | Does |
|---|---|---|
| `pforte` | no | opens the UI |
| `pforte completion zsh` | no | prints the completion script |
| `pfortectl check <draft>` | no | validates the draft and prints the rendered pf rules |
| `pfortectl apply <draft> [--sha256 <hex>] [--json]` | yes | the procedure above |
| `pfortectl status [--json]` | yes | pf state, loaded rules, counters, addresses, other anchors |
| `pfortectl refresh` | yes | resolves host names again and replaces table contents. Only while the confirmed rules are the loaded ones |
| `pfortectl boot [--startup]` | yes | loads the confirmed rules and enables pf |
| `pfortectl off` | yes | flushes the anchor and releases the pf token |
| `pfortectl install [--yes]` | yes | copies itself, creates `/etc/pforte`, registers the LaunchDaemon |
| `pfortectl uninstall [--yes]` | yes | takes the rules out of pf and removes the files. Keeps the draft |
| `pfortectl version`, `pfortectl help` | no | version and license, usage |

Exit codes: 0 done; 1 failed, for `apply`: the draft was not loaded; 2 wrong usage; 3 `apply` was not
confirmed and the previous rules are active again; 4 the rollback failed, of this `apply` or of an earlier
one that `apply`, `boot` or `refresh` found, also when its record is damaged.

- **refresh** has no countdown, no confirmation and no rollback, so that it can run unattended. It prints
  for every rule whose table changed which addresses were added and removed. A `pfctl` that failed or was
  killed may have done its work before, so that change is printed too, marked `UNCERTAIN`. The DNS
  answers decide: whoever controls a name decides which addresses its rule covers. A rule that keeps the
  user connected must therefore name addresses, not host names.
- **boot** renders again from `rules.json` and `addresses.json`, so it needs no network. It waits up to 30
  seconds for the main ruleset to evaluate `com.apple/*`, loads the rules in any case, and fails when the
  anchor point is still missing. With `--startup` it does nothing when rules were already loaded or
  switched off since the restart, because launchd also starts the daemon when `install` registers it.
- **install** refuses a place that others can change. Running it again is the upgrade: files that are
  right stay, loaded rules do not change.
- **uninstall** takes the rules out first. If pf refuses, nothing is removed.
- **completion** is a command of `pforte` and covers both programs with one script, because `pfortectl` is
  normally not on the `PATH` and runs as root, so it gets nothing that it does not need. The script,
  `cmd/pforte/completion.zsh`, is written by hand, and a test compares it with the commands and flags of
  `pfortectl`.

### Status interface

`status` takes no lock and changes nothing, so it also works during a countdown. `status --json` is the
interface to the UI, defined in `internal/helper/report`: a document with `version` 1. New fields do not
change the version, a changed or removed one does, and the UI refuses another version.

- `loaded` is `nothing`, `confirmed`, `different` or `unknown`. Rules are compared by a hash of what pf
  printed right after the load, tables by content.
- `rules` has the counters, in the order in which pf asks the rules, each with `id` and, if there is one,
  `name`.
- Parts that cannot be read are listed in `problems`. There is no status only when pf itself does not
  answer.
- Names and rules of other anchors are untrusted text. The UI and the text output remove control
  characters.

### Apply interface

`apply --json` prints one JSON object per line, also defined in `internal/helper/report`:

| `event` | Fields | Meaning |
|---|---|---|
| `message` | `text` | something the user should know |
| `alert` | `text` | the same, but to be shown before all other messages: the rules will not do what they say, because the main ruleset does not evaluate `com.apple/*` |
| `question` | `ends`, `seconds` | the new rules are active and an answer counts from now on. `ends` is the time of day when the countdown is over, `seconds` its whole length |
| `stuck` | `repair`, `command` | the rollback failed. `repair` is `restore` or `off`, `command` does it |

- The format changes only what is printed. The answer is read in the same way, a `yes` line, and the exit
  code says how it ended. Errors go to the standard error as text.
- A reader ignores kinds that it does not know. A change that it must not ignore gets another flag, so
  that an older `pfortectl` refuses it.
- Before an apply the UI looks into `pfortectl help`, which needs no root: for `--json`, and for the line
  `Fields of a rule:`, which must name every field that the UI may write. A `pfortectl` without one of them
  would refuse the file as one with an unknown field, so the UI stops before `sudo` and says that the
  matching `pfortectl` has to be installed.

## Screens

```
 PF:     unknown, r asks         <A> Apply    <space>  Toggle   <1> Rules
 Draft:  2 changes not applied   <a> Add      <ctrl-d> Delete   <2> Status
 Rules:  4, 1 disabled           <e> Edit     <J/K>    Move     <3> Anchors
                                 <d> Detail   </>      Filter   <?> Help
┌────────────────────────────────── rules[4] ──────────────────────────────────┐
│  #  NAME           STATE     DIR  ACTION  PROTO  REMOTE         PORTS  IFACE │
│> 1  Bad network    enabled   out  block   any    203.0.113.0/~  all    any   │
│  2  telemetry      disabled  out  block   tcp    telemetry.ex~  443    any   │
│  3  SSH from home  enabled   in   pass    tcp    192.0.2.0/24   22     en0   │
│  4  SSH from any~  enabled   in   block   tcp    any            22     any   │
│                                                                              │
└──────────────────────────────────────────────────────────────────────────────┘
```

Header, one bordered table over the whole width, and windows in front of it. The header has the state of
pf, of the draft and the number of rules on the left, the most important keys on the right. The bottom
lines are for messages.

- **Rules:** the draft, by name. The id is only in the details of a rule. Nothing is live until `A`. The
  table cannot be sorted, because the order decides which rule wins. A filter hides rules, so they cannot be
  moved while it is active, and every other key acts on the rule that is shown.
- **Status:** pf state, counters per rule, resolved addresses and their age.
- **Other anchors:** read-only.

Everything else is a window: the details of a rule, the form with validation while typing, the question
before a delete, the difference with the warnings before an apply, the countdown, errors, and the help with
keys, files, version and license. The one in front gets all keys but ctrl-c.

```
 PF:     on                      <A> Apply    <space>  Toggle   <1> Rules
 Draft:  2 changes not applied   <a> Add      <ctrl-d> Delete   <2> Status
 Rules:  4, 1 disabled           <e> Edit     <J/K>    Move     <3> Anchors
                                 <d> Detail   </>      Filter   <?> Help
┌────────────────────────────────── rules[4] ──────────────────────────────────┐
│  # ┌──────────────────────── Confirm new rules ─────────────────────────┐ACE │
│  1 │                                                                    │y   │
│  2 │ Active for 17 more seconds                                         │y   │
│> 3 │ [██████████████████████░░░░░░░░░░░░░░░░░░]                         │0   │
│  4 │                                                                    │y   │
│    │ Open a NEW connection to this machine now, for example a second    │    │
│    │ ssh session, and a NEW one from it to something that must keep     │    │
│    │ working.                                                           │    │
│    │ A connection that is already open proves nothing, pf lets it       │    │
│    │ continue.                                                          │    │
│    │                                                                    │    │
│    │ Type yes to keep them: yes                                         │    │
│    │                                                                    │    │
│    │              enter keep            esc roll back now               │    │
│    └────────────────────────────────────────────────────────────────────┘    │
│                                                                              │
└──────────────────────────────────────────────────────────────────────────────┘
```

The UI opens without root. The smallest terminal is 80x24. No information depends on colour, and
`NO_COLOR` is respected: the selected row has a `>` and is shown in reverse video. Every piece of text is
cleaned of control characters in one place before it reaches the terminal, also what `pfortectl` prints.

- **Colours** are those of the stock skin of k9s, as exact values, because a theme changes the first 16. Every
  cell has a background, so the colour of the terminal does not show through. The cursor takes the colour of its
  row, as in k9s. `config.json` beside the draft's default path replaces single colours. It takes only `#rrggbb`
  and two fixed words, so nothing from the file reaches the terminal as it is. A mistake in it never stops the UI,
  because a colour is no reason not to manage the firewall.
- **Quit** is `:q` or ctrl-c. `q` alone only says so, because one key is too easy to hit. It works the same in
  front of the windows that have no way back to the table, such as the one for a draft that cannot be used.
- **The logo** is in the header only when the keys leave the room for it, from 100 columns on.

### sudo and the terminal

- `sudo -n` runs `pfortectl` with pipes, so the table and the countdown stay on the screen. If `sudo` needs
  a password, the terminal is handed to `sudo -v` first. The UI never sees the password.
- When `sudo` still refuses after that, it never remembers a password (`timestamp_timeout=0`). Then the
  terminal is handed to `pfortectl apply`, which asks its question there. From that decision on, `esc` does
  nothing and ctrl-c waits for the end, so the result is never lost.
- `pfortectl` runs in a process group of its own, so that a signal to the group of the UI does not reach it,
  but in the same session, because `sudo` remembers the password per terminal.
- The live state is read when the user presses `r`, and after an apply. The second one uses only `sudo -n`,
  so nothing ever asks for a password unasked. While an apply runs, a status that needs the password is
  not read: the terminal belongs to the apply.

### Countdown window

The window only shows what `pfortectl` does and passes on an answer, so no fault of the UI can keep rules.

- Only the word `yes`, typed into this window, and `enter` keep the rules. No single key does.
- `esc` rolls back at once, also while the rules are still being loaded. So does ctrl-c, which then waits
  for the end of the rollback. A second ctrl-c does not wait.
- No other window opens in front of it, whatever arrives during an apply. An answer about the state of pf
  that is older than the apply is dropped.
- The time, the advice and the question are always visible. The messages of `pfortectl` are above them, an
  alert first, and scroll with `up`, `down`, `pgup` and `pgdown`, which never change the answer.
- A terminal that is too small for the window shows the time that is left and that `esc` rolls back.
- Keys count only after none has come for 300 ms, so that what was meant for the screen before does
  nothing. The same holds for the other windows that open while the user may be typing: the end of an
  apply, a state of pf that could not be read, and the new difference when another program changed the
  draft before OK. The last one also puts Cancel in front.
- When the UI ends before the apply does, its last words say what happens to the rules: they are rolled
  back, or, after a `yes` without an answer yet, probably confirmed.
- The time shown comes from `ends` and `seconds`. Like in `pfortectl`, the clock that went further counts,
  so it is never more than what is left.
- A success, and a rollback that the user asked for, is one line below the table. Everything else stays in a
  window with what `pfortectl` printed.
- A failed rollback needs the word `ok` to be closed, so no key that was meant for something else hides the
  command. A terminal that is too small for the window says that the rollback failed and how to get at the
  command. When the UI ends before the `ok`, it prints the command.
- After the `ok` the UI does not keep the command: any later `pfortectl` may have rolled the failed apply
  back, and then the command could take valid rules out of pf. Until a later apply shows its question, is
  confirmed or is rolled back, the last words of the UI only point to `status`.

### Draft handling

- Every accepted change is saved at once, so the screen and the file agree.
- A new rule needs a name. An existing one without a name can be saved as it is.
- The message below the table has room for one warning. That the rule comes too late wins, then that it makes a
  later one come too late, then the others. A move shows only the first two.
- A draft that cannot be read or is not valid is never overwritten silently. The user corrects it and
  reads it again, or starts a new one and the old file stays as `rules.json.bak.<n>`.
- A save is refused when another program changed the file since it was read. The user takes the file or
  keeps the own version, again with a backup.
- Without a draft but with confirmed rules, the UI offers to start from those.
- A link in place of the draft is kept, the file behind it is replaced. `pfortectl apply` does not accept
  a link, so the UI passes the resolved path.

## Build and tests

- Go, the modules, the container images (with digests), the tools and the actions are pinned. The Go
  version is in `Dockerfile`, which builds the binaries, and in `go.mod`.
- `make` is the only entry point. Build, lint and tests run in containers, only `check-pf` and
  `integration` run on the host.
- `make lint` includes a check that `pfortectl` depends on the standard library and `internal/` only, and
  first proves that the check notices a violation.
- Validation and rendering are pure functions, tested without pf. Rendered samples are golden files.
- The commands are tested with real processes against a stand-in for `pfctl` and `launchctl`, including
  SIGKILL of either or both processes of an apply at different moments.
- The UI is tested as a model, and `TestUIAndHelper` runs it in a pseudo terminal together with the real
  apply and the watchdog: yes, esc, ctrl-c, early keys, no answer, a closed terminal, and a killed UI, also right after the yes.
- `make check-pf` passes the golden files and the output of the built `pfortectl` to `pfctl -n` on a Mac.
  It needs no root and loads nothing.
- `make integration` runs `scripts/integration-macos.sh`, which tests the installed helper as root with
  the real pf. It refuses to run anywhere but on a GitHub-hosted macOS runner.
- The binaries are built without cgo and with `-trimpath`, for macOS 13 or later on arm64 and amd64.

## CI and release

- `ci.yml` runs `validate.yml` for pull requests and `main`: `lint`, `vulncheck`, `test`, `build` and
  `dist` on Linux, then `check-pf` and `integration` with those binaries on macOS 26, arm64 and Intel.
- `release-please.yml` keeps a release pull request from the Conventional Commits on `main`. Merging it
  creates the tag and the release. The first version is 0.1.0.
- `release.yml` runs `validate.yml` for the tag and publishes the archives of that run, so what was tested
  is what users get. The publishing job alone has write permissions and runs no code of the repository.
  It attests the build provenance of the archives.
- **A failed release.** release-please publishes the release before `release.yml` has tested the tag, so a
  failure leaves a release without archives. "Re-run failed jobs" repeats it. "Re-run all jobs" does not:
  it finds the release already made and publishes nothing. If the cause is in the code, fix it on `main`
  and release the next patch version. The tag is never moved, and the notes of the empty release can say
  which version replaces it.
- An archive holds both binaries, the README, the license, the plist and the third-party licenses. Owner,
  mode, order and time of the files are fixed, so that a rebuild can give the same bytes.
- The binaries have no Developer ID signature and are not notarized.
- The release pull request needs the repository setting "Allow GitHub Actions to create and approve pull
  requests" (Settings, Actions, General). Without it `release-please.yml` fails.
- The release pull request is opened with `GITHUB_TOKEN`, and GitHub starts no workflows for those: close
  and reopen it to get the checks.
- Dependabot proposes updates weekly. Nothing is merged automatically.

## Limitations

- **Both processes killed during the countdown.** The unconfirmed rules stay loaded. `apply`, `boot` and
  `refresh` roll them back before they do anything else, unless the record of the apply is damaged: then
  they stop with exit code 4 and name the `off` command. `off` and `uninstall` empty the anchor instead,
  because nothing is loaded after them anyway. `status` only reports it. A restart returns to the
  confirmed rules.
- **No default policy.** What no rule matches is left to the rest of pf.
- **`pass` is final for the whole pf ruleset.** It can bypass a later rule of another application, for
  example a VPN kill switch.
- **IPv6 neighbour discovery.** A `block` rule with protocol `any` or `icmp` and no remote also hits it
  and can cut IPv6. Such a rule with interface `any` also covers loopback, which the stock `/etc/pf.conf`
  does not exempt.
- **`pass` creates state only from a TCP SYN** (pf default `flags S/SA`). A connection that was open before
  the change and has no state does not match a `pass` rule and can be cut by a later `block`. This is one
  reason to test with a new connection.
- **Open connections** survive a new `block` rule unless it covers the whole remote, see above.
- **Runtime directory.** On macOS `/var/run` belongs to root but is writable by the group `daemon`. A
  process of that group cannot write into `/var/run/pforte`, but can rename it. Then the lock and the
  record of a running apply are lost to the next command. A replacement that does not belong to root is
  refused.
- **Host names** are resolved at `apply` and `refresh` only. There is no periodic refresh. A host behind a
  CDN shares its addresses with others.
- **`off`** lasts until the next boot or `boot`.
- **pf filters by address, port and interface,** not by application.
- **ACLs** on files are not checked by the self-check.

## Verified

- **By `pfctl -n` on macOS** (Darwin 25.6.0, no root, nothing loaded): the rendered samples parse, with
  tables of IPv4 and IPv6 addresses, port ranges, interfaces, logging and labels. pf expands a `pass` rule
  for TCP to `flags S/SA keep state`.
- **By tests with real processes and a stand-in for `pfctl`:** apply, confirmation, expiry, rollback, the
  watchdog and both takeovers, `boot`, `refresh`, `off`, `status`, `install` and `uninstall`. They show
  that the logic is right if the real `pfctl` behaves like the stand-in.
- **By running the built UI in a pseudo terminal** on macOS with a stand-in for `sudo pfortectl`, at 80x24
  and 200x50: table, filter, windows, and an apply that is confirmed, rejected, expired, failed, or whose
  rollback fails.
- **By running it with a real `sudo`** in Linux containers (1.9.17p2, and 1.9.16p2 with PAM): the password
  prompt and a wrong password, `sudo` remembers the password for the child with pipes, it leaves the mode
  of the terminal and the keys alone, a killed UI ends the pipe, and `timestamp_timeout=0`. Done once by
  hand.
- **By a small program in a pseudo terminal on macOS**, without root: the flush of the terminal input
  (`terminal_darwin.go`), 6 cases as expected. This was done once by hand, no check in the repository
  repeats it.

## Not verified yet

All of this needs root and the real pf. The first group is what `scripts/integration-macos.sh` checks on
the GitHub runner:

- Rules in `com.apple/900.pforte` are evaluated and block traffic, IPv4 and IPv6.
- They stay when `/etc/pf.conf` is loaded again.
- The live output of `pfctl` (rules, tables, labels, references, anchors) has the form that the code
  expects, and a snapshot can be loaded back.
- `launchctl` registers, starts and removes the LaunchDaemon.
- A new `block` rule for a whole remote ends open connections.

The script does not cover these:

- The order of the LaunchDaemon and Apple's own pf job at a real boot. The script only simulates a restart
  by removing the runtime state and starting the daemon again.
- A real sleep of the machine during the countdown. The clock logic has unit tests.
- The flush of the terminal input when `pfortectl` runs under a real `sudo`. The UI needs it only when `sudo`
  never remembers a password.
- The countdown window with the `sudo` of macOS, which is a build of Apple.
- That a `pass` rule ends the evaluation of other anchors. This is from pf.conf(5).

## Open question

- **Default policy.** A "block all inbound" switch would first have to allow loopback, DHCP and ICMPv6
  neighbour discovery, otherwise the machine loses its network.
