# pforte

A terminal UI for the macOS pf firewall: inbound and outbound rules in an anchor of their own, and an automatic rollback when a change is not confirmed.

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

You edit a draft. Nothing is live until you apply it, and an applied change stays only if you type `yes` within 30 seconds.

## Safety model

- **Two binaries.** `pforte` is the UI and runs as you; it refuses to run as root. `pfortectl` is the helper that runs as root through `sudo`. It is built from the Go standard library only and accepts rules only in the [model below](#rules), never raw pf syntax.
- **Its own anchor.** All rules live in the pf anchor `com.apple/900.pforte`, which the stock `/etc/pf.conf` evaluates through `com.apple/*`. pforte never edits `/etc/pf.conf` and never changes the rules of other software.
- **Rollback.** `apply` first records what is loaded, then starts a watchdog process, and only the watchdog loads the new rules. If the 30 seconds pass, you answer anything but `yes`, press `ctrl-c`, the UI ends or crashes, or the terminal goes away, the watchdog puts back what was loaded before.
- **Confirmed rules only.** At startup the helper reads only root-owned files in `/etc/pforte`, never your draft. A restart during the countdown therefore returns to the last confirmed rules.

What runs as root: `pfortectl` when you call it with `sudo` (the UI does that when you take OK in the apply window and when you press `r`, and it reads the state of pf by itself after an apply if `sudo` does not need a password then), its watchdog during an apply, and `pfortectl boot --startup`, once at every start of the Mac. No process stays running.

**Your password.** `sudo` itself asks for it in the terminal, `pforte` never sees it. While `sudo` remembers it, usually for some minutes, it does not ask again. `sudo` can be set up never to remember a password (`timestamp_timeout=0`). Then the UI gives the terminal to `pfortectl` for the apply, and you answer there.

The details are in [docs/design.md](docs/design.md), the trust boundaries in [SECURITY.md](SECURITY.md).

## Requirements

- macOS 13 or later, on Apple silicon or Intel. The integration test is set up for macOS 26 only.
- An administrator account that may use `sudo`.
- A terminal of at least 80x24 characters.
- To build from source: `git`, `make` and Docker. Go is not needed on the host.

## Install

### From a release

Releases are on the [releases page](https://github.com/jC3rny/pforte/releases). If it is empty, none has been published yet and [building from source](#from-source) is the only way. The commands below use version 0.1.0 on Apple silicon as the example; Intel is `amd64`. There is no Homebrew tap.

Download the archive and `SHA256SUMS` into one directory and check them:

```sh
gh release download v0.1.0 --repo jC3rny/pforte --pattern '*_darwin_arm64.tar.gz' --pattern SHA256SUMS
shasum -a 256 --ignore-missing -c SHA256SUMS
gh attestation verify pforte_0.1.0_darwin_arm64.tar.gz --repo jC3rny/pforte \
  --signer-workflow jC3rny/pforte/.github/workflows/release.yml
```

The checksum shows that the download is complete. The attestation shows that the release workflow of this repository built the archive.

Then unpack it, install the helper and put the UI on your `PATH`:

```sh
tar -xzf pforte_0.1.0_darwin_arm64.tar.gz
cd pforte_0.1.0_darwin_arm64
sudo ./pfortectl install
sudo mkdir -p /usr/local/bin
sudo cp pforte /usr/local/bin/pforte
```

`install` lists what it will write and asks first. It refuses when `/usr/local` or `/usr/local/libexec` can be changed by anyone but root, and prints the command that corrects it. Think before you run that one if another program, such as Homebrew on Intel, relies on the ownership.

### The binaries are not signed

The binaries are neither signed with an Apple Developer ID nor notarized, so Apple has not checked them and macOS cannot tell you who made them. A browser marks downloaded files as quarantined, and Gatekeeper then refuses to start such a program. If that happens, first verify the archive as above, then remove the mark from these two files only:

```sh
xattr -d com.apple.quarantine pforte pfortectl
```

Do not turn Gatekeeper off for the whole system. If you do not want to trust the binaries, build them yourself.

### From source

```sh
git clone https://github.com/jC3rny/pforte.git
cd pforte
make build
sudo ./dist/pfortectl-darwin-arm64 install
sudo mkdir -p /usr/local/bin
sudo cp dist/pforte-darwin-arm64 /usr/local/bin/pforte
```

### Upgrade

Run `install` of the new `pfortectl` and replace `pforte`, both from the same version. A `pforte` that finds a `pfortectl` without what it needs, for example an older one that does not know the names of rules, says so and loads nothing. The confirmed rules and the loaded rules stay as they are, and files without names stay valid. An older `pfortectl` refuses a file with names, also the confirmed one at the next start. If you go back to an older version, first apply a draft without names.

## Quick start

1. Run `pforte`.
2. Press `a`, give the rule a name, choose what it does and press `enter`. The rule is now in the draft.
3. Press `A` to see what would change, then `enter` for OK. `sudo` may ask for your password.
4. The new rules are active, and a window counts down 30 seconds. Open a **new** connection that must keep working: to this machine if you changed inbound rules, for example a second ssh session, and from it if you changed outbound ones. A connection that is already open proves nothing, because pf lets it continue without asking the rules.
5. Type `yes` and press `enter` to keep the rules. Press `esc` to go back at once, or do nothing. What you typed before the window appeared does not count.

The first apply on a machine that you reach only over the network is safer with a second way in.

## Rules

The first matching rule wins, see [the order](#the-order-of-the-rules). The draft is JSON, and you can edit it in the UI or by hand:

```json
{
  "version": 1,
  "rules": [
    {
      "id": "7f3a90be",
      "name": "Bad network",
      "direction": "out",
      "action": "block",
      "remote": ["203.0.113.0/24", "2001:db8::/32"]
    },
    {
      "id": "telemetry",
      "direction": "out",
      "action": "block",
      "state": "disabled",
      "protocol": "tcp",
      "remote": ["telemetry.example.com"],
      "ports": ["443"]
    },
    {
      "id": "a3f91c07",
      "name": "SSH from home",
      "direction": "in",
      "action": "pass",
      "protocol": "tcp",
      "remote": ["192.0.2.0/24"],
      "ports": ["22"],
      "interface": "en0",
      "note": "ssh only from the local network"
    },
    {
      "id": "c04d5e18",
      "name": "SSH from anywhere",
      "direction": "in",
      "action": "block",
      "protocol": "tcp",
      "ports": ["22"],
      "log": "on"
    }
  ]
}
```

| Field | Values | Default |
|---|---|---|
| `id` | what pf knows the rule by, unique, 1 to 29 characters of `a-z`, `0-9` and `-`, not starting with `-`. The UI makes up a random one, which never changes | required |
| `name` | what you call the rule: one line of up to 60 visible characters, never passed to pf. Two rules may have the same | empty, the `id` is shown instead. The form wants one for a new rule |
| `direction` | `in`, `out` | required |
| `action` | `pass`, `block` | required |
| `state` | `enabled`, `disabled` | `enabled` |
| `protocol` | `any`, `tcp`, `udp`, `icmp` (ICMP and ICMPv6) | `any` |
| `remote` | `"any"`, or a list of up to 256 addresses, networks and host names | `any` |
| `ports` | list of up to 32 ports and ranges such as `"8000-8010"`, only for `tcp` and `udp` | all |
| `interface` | `any`, or a name such as `en0` | `any` |
| `log` | `off`, `on` (pf writes to its log interface, pforte does not show it) | `off` |
| `note` | one line for you, up to 200 characters, never passed to pf | empty |

`remote` is always the other side. `ports` are the local ports for `in` and the remote ports for `out`. A file has at most 256 rules and 1 MiB. Unknown or repeated fields, empty lists and networks with host bits set are errors.

`pfortectl check` shows what pf would get. For the draft above:

```
Warning: rule "SSH from home": a pass rule is final, it can bypass later rules of other software, for example a VPN kill switch
# Rendered by pforte, changes made here are lost.
table <r_7f3a90be> { 203.0.113.0/24 2001:db8::/32 }
table <r_a3f91c07> { 192.0.2.0/24 }
# rule 1 "Bad network"
block out quick from any to <r_7f3a90be> label "7f3a90be"
# rule 3 "SSH from home"
pass in quick on en0 proto tcp from <r_a3f91c07> to any port { 22 } label "a3f91c07"
# rule 4 "SSH from anywhere"
block in log quick proto tcp from any to any port { 22 } label "c04d5e18"
```

The comments are for you. What `pfctl` gets has none, so nothing that you write into a name can reach pf.

### The order of the rules

pf goes through the rules from the top, and the first one that matches decides. So the exception comes before the general rule: above, ssh from home is let in by rule 3 before rule 4 blocks it from anywhere. The other way round rule 4 would decide for everyone, and `pforte` says so:

```
Warning: rule "SSH from home" never applies, rule 3 "SSH from anywhere" above it already covers the same traffic. Move it up with K.
```

You see this after you add, edit, move or enable a rule, in its details and before an apply. `pfortectl check` and `apply` print it too. It is a hint only: nothing is stopped, and the order stays as you made it.

The warning comes only when it is certain, that is when one enabled rule above covers everything that the rule could match. It does not come for a part of the traffic, for several rules that cover it only together, or when it depends on the addresses behind a host name. So no warning does not mean that the order is right.

A `block` rule for TCP behind such a `pass` rule gets another text, that it blocks no new connection: it can still hit [packets of connections that pf does not know](#limitations).

## Commands

| Command | Description |
|---|---|
| `pforte [--draft <path>]` | Open the UI |
| `pforte completion zsh` | Print the [completion script for zsh](#completion-in-zsh) |
| `pforte version`, `pforte help` | Show version and license, or the help |

`pforte` exits with 0 when done, 1 on a failure, 2 on wrong usage and 130 when a signal interrupted it. It uses no colours when `NO_COLOR` is set.

`install` puts the helper at `/usr/local/libexec/pfortectl`, which is normally not on the `PATH`: call it by its full path.

| Command | Root | Description |
|---|---|---|
| `pfortectl check <draft>` | no | Validate a draft, resolve its host names and print the pf rules |
| `pfortectl apply <draft> [--sha256 <hex>] [--json]` | yes | Load a draft, keep it only if you [confirm it](#confirm-from-a-script). [Names and notes](#a-new-name-needs-no-countdown) alone are saved without a load. With `--sha256` only a file with that hash is accepted. `--json` prints [events for programs](#confirm-from-a-script) |
| `pfortectl status [--json]` | yes | State of pf, what is loaded, counters, addresses, other anchors. Changes nothing |
| `pfortectl refresh` | yes | Resolve the host names of the confirmed rules again. Changes the live rules [without a confirmation](#refresh-has-no-rollback) and prints the addresses that came and went |
| `pfortectl boot [--startup]` | yes | Load the confirmed rules. With `--startup` only if nothing was loaded or switched off since the restart |
| `pfortectl off` | yes | Take the rules out of pf until the next restart or `boot` |
| `pfortectl install [--yes]` | yes | Install the helper and the LaunchDaemon. `--yes` skips the question |
| `pfortectl uninstall [--yes]` | yes | Remove the rules and everything that `install` wrote |
| `pfortectl version`, `pfortectl help` | no | Show version and license, or the help |

| Exit code | Meaning |
|---|---|
| 0 | Done. For `apply`: confirmed |
| 1 | Failed. For `apply`: the draft was not loaded |
| 2 | Wrong usage |
| 3 | Only `apply`: not confirmed, the previous rules are active again |
| 4 | [The rollback failed](#the-rollback-failed), the unconfirmed rules may still be active. Also from `boot` and `refresh`, when they could not roll back an earlier apply or its record is damaged |

### Completion in zsh

Add this line to `~/.zshrc`, below the one that runs `compinit`, and open a new terminal:

```sh
eval "$(pforte completion zsh)"
```

`tab` then completes the commands, the flags and the draft files of `pforte` and `pfortectl`, also behind `sudo` and with the full path `/usr/local/libexec/pfortectl`. It only looks at file names and runs neither `pfortectl` nor `sudo`. There is no completion for other shells.

### Confirm from a script

`apply` accepts only an answer that arrives after the question. It discards everything before it: on a terminal the pending input with an unfinished line, from a pipe all that comes until it has been silent for 100 ms. A script therefore has to wait for the question before it writes `yes` and a line end. `yes yes | sudo pfortectl apply` confirms nothing: an input that does not stop is refused, normally before anything is loaded. If it is noticed only at the question, the rules are rolled back. A program that writes `yes` again and again with pauses does confirm, so do not use one.

With `--json`, which the UI uses, `apply` prints one JSON object per line instead of text. `event` is `message` (with `text`), `alert` (the same, but to be shown first), `question` (the rules are active and an answer counts from now on, with `ends` and `seconds`) or `stuck` (the [rollback failed](#the-rollback-failed), with the `command` to run). Ignore other kinds. Errors go to the standard error, and the exit code says how it ended.

### A new name needs no countdown

pf knows neither names nor notes. When nothing else differs from the confirmed rules, `apply` saves the draft and leaves pf as it is: nothing is loaded, no connection ends, the counters go on, and there is nothing to confirm. It does so only after it has checked that pf is enabled, has exactly the confirmed rules and addresses loaded, and would get the same text again, also with the addresses that the host names have now. Otherwise, for example after `off`, it loads the rules and asks as usual.

### `refresh` has no rollback

`refresh` changes the live rules without a countdown, a confirmation or a rollback, and connections that are open may continue. It prints the added and removed addresses of every rule whose table changed. When `pfctl` fails, the change may still have happened, so it is printed too, marked `UNCERTAIN`. The owner of a host name decides which addresses its rule covers. Use addresses instead of names in every rule that keeps you connected, such as the `pass` rule for your ssh session.

## Keys

| Where | Key | Does |
|---|---|---|
| Everywhere | `1` `2` `3` | Rules, status, other anchors |
| | `:` | The same by name: `:rules`, `:status`, `:anchors`, also `:help` |
| | `?` | Help |
| | `r` | Read the state of pf with `sudo pfortectl status` |
| | `esc` | Close the window, clear the filter, back to the rules |
| | arrows, `pgup`, `pgdown`, `home`, `end`, `j`, `k`, `g`, `G` | Move and scroll |
| | `:q`, `:quit`, `ctrl-c` | Quit. Every accepted change is already saved in the draft. `q` alone only reminds you of `:q` |
| Rules | `d`, `enter` | Show everything about the rule |
| | `a` | Add a rule at the end |
| | `e` | Edit the rule |
| | `space` | Enable or disable the rule |
| | `ctrl-d` | Delete the rule, after a question |
| | `J`, `K` | Move the rule down or up, not while a filter is active |
| | `/` | Show only the rules that contain a text, in any column, the id or the note |
| | `A` | Show what would change, then apply it |
| Form | `tab`, `down` / `shift-tab`, `up` | Next or previous field |
| | `space`, `left`, `right` | Change a choice |
| | `enter`, `ctrl-s` | Save the rule in the draft |
| | `esc` | Leave without saving |
| Question | `enter` | Take the button in brackets |
| | `tab`, `left`, `right` | Change the button |
| Countdown | `yes` and `enter` | Keep the new rules |
| | `esc` | Bring the previous rules back at once, also in a terminal that is too small for the window |
| | `up`, `down`, `pgup`, `pgdown` | Scroll the messages of `pfortectl` above the time |

A window in front gets all keys, only `ctrl-c` always works. The table cannot be sorted, because the order of the rules decides which one wins.

## Colours

The colours are those of the stock skin of k9s. To change some, name them in `~/.config/pforte/config.json`, the rest stays:

```json
{
  "colors": {
    "border": "#87cefa",
    "logo": "#ffa500",
    "background": "default"
  }
}
```

A value is `#rrggbb`, or `default` for the colour of the terminal. pforte reads the file when it starts. With a mistake
in it the UI uses the stock colours and says what is wrong. `NO_COLOR` wins over the file.

| Name | Colour of | Stock |
|---|---|---|
| `background` | Everything behind the text | `#000000` |
| `text`, `strong`, `hint` | Text, values and headers, descriptions of keys | `#5f9ea0`, `#ffffff`, `#999999` |
| `border`, `window` | Border of the table and views, of a window in front | `#87cefa`, `#1e90ff` |
| `title`, `count` | Title in the border, number of rules in it | `#00ffff`, `#ffefd5` |
| `logo`, `label` | Logo, names of values in the header | `#ffa500`, `#ffa500` |
| `key`, `number` | Keys, keys that are numbers | `#1e90ff`, `#ff00ff` |
| `enabled`, `disabled` | Row of a rule | `#87cefa`, `#778899` |
| `cursor`, `cursor_text` | Row with the cursor. `row` stands for the colour that the row has without it | `row`, `#000000` |
| `button` | Button or field that gets the next key | `#1e90ff` |
| `pass`, `block` | Action of a rule | `#98fb98`, `#ff4500` |
| `good`, `warning`, `error` | Messages | `#98fb98`, `#ff8c00`, `#ff4500` |

## Files

| Path | Content |
|---|---|
| `~/.config/pforte/config.json` | Your colours, or below `$XDG_CONFIG_HOME` when that is set. pforte only reads it |
| `~/.config/pforte/rules.json` | Your draft, or below `$XDG_CONFIG_HOME` when that is set. Backups beside it are named `rules.json.bak.<n>` |
| `/etc/pforte/rules.json` | The confirmed rules |
| `/etc/pforte/addresses.json` | The last known addresses of their host names |
| `/etc/pforte/pforte.conf` | Both rendered as pf rules, with the names as comments, for people to read. pforte does not load it |
| `/var/run/pforte/` | State until the next restart: lock, pf reference, running and last apply |
| `/usr/local/libexec/pfortectl` | The helper |
| `/Library/LaunchDaemons/io.github.jc3rny.pforte.plist` | Runs `pfortectl boot --startup` at every start |
| `/var/log/pforte.log` | Output of that daemon |

## When something goes wrong

### You are locked out during the countdown

Wait. The previous rules come back after 30 seconds, or earlier when your connection is gone.

### You confirmed rules that lock you out

A restart does not help, it loads the confirmed rules again. At the machine itself run:

```sh
sudo /usr/local/libexec/pfortectl off
```

Then correct the draft and apply it, before the next restart and before you run `boot`: `boot` loads the confirmed rules without a countdown, and until you confirm others these are the rules that locked you out. If the helper is damaged, this empties the anchor without it:

```sh
sudo pfctl -a com.apple/900.pforte -F rules
```

### The rollback failed

Rules that you did not confirm may still be active. `apply`, `boot` or `refresh` ended with exit code 4 and printed a command. The UI shows it in a window that closes only when you type `ok`, and prints it when you quit before that. Run the command in another terminal. Normally it restores the previous rules and is one of these:

```sh
sudo /sbin/pfctl -a com.apple/900.pforte -f /var/run/pforte/previous.conf
sudo /sbin/pfctl -a com.apple/900.pforte -F rules
```

If it does not help, run `sudo /usr/local/libexec/pfortectl off`, or restart the Mac to return to the last confirmed rules.

When the record of an earlier apply is damaged, the previous rules are lost with it, and nothing is loaded until you empty the anchor. Then the printed command is `off`. Afterwards `boot` loads the confirmed rules again:

```sh
sudo /usr/local/libexec/pfortectl off
sudo /usr/local/libexec/pfortectl boot
```

`pfortectl status` shows the command too: under `last apply`, or as a problem when the record is damaged. The one under `last apply` only counts while `status` also says that an apply waits: after `off` it is still there, but its file is gone. After your `ok` the UI does not repeat the command, it only points to `status` when you quit.

### pf stays enabled after a rollback

When `apply` says that pf was disabled before and is still enabled, the rules are back but a reference that keeps pf enabled may be left. List the references and give the one back that belongs to no running program:

```sh
sudo pfctl -s References
sudo pfctl -X <token>
```

A restart removes it too.

### The rules have no effect

Run `sudo /usr/local/libexec/pfortectl status`. pf must be enabled, and the main ruleset must evaluate `com.apple/*`. If it does not, other software has replaced the main ruleset. After a restart, look into `/var/log/pforte.log` too.

## Uninstall

```sh
sudo /usr/local/libexec/pfortectl uninstall
sudo rm /usr/local/bin/pforte
```

`uninstall` lists what it removes and asks first. Your draft in `~/.config/pforte` stays.

## Limitations

- **When both processes of an apply are killed** during the countdown, the unconfirmed rules stay loaded. The next `apply`, `boot` or `refresh` rolls them back, or ends with exit code 4 when the record of the apply is damaged. `off` and `uninstall` empty the anchor instead, and a restart returns to the confirmed rules. `status` only reports it. When one of the two dies, the other one rolls back.
- **There is no default policy.** What no rule matches is left to the rest of pf.
- **A `pass` rule is final for the whole pf ruleset.** It skips all later rules, also those of other software, and can bypass a VPN kill switch.
- **A `block` rule without a remote, with protocol `any` or `icmp`,** also blocks ICMPv6 neighbour discovery and can cut IPv6. pf filters the loopback interface too, so with interface `any` such a rule also covers connections inside the machine.
- **Connections that were open before pf knew them.** For TCP, a `pass` rule matches only the packet that opens a connection (pf default `flags S/SA`). An open connection without a state in pf does not match it and can be cut by a later `block`. This is one more reason to test with a new connection.
- **Open connections after a new `block` rule.** pf lets them continue. After the confirmation pforte ends them only for a new or changed rule that covers its whole remote: a remote is given, protocol, ports and interface are left at their defaults, and no enabled `pass` rule for the same direction comes before it. It then ends the connections from that remote for `in`, to that remote for `out`. For other new or changed `block` rules, and for unchanged ones whose host names have new addresses, `apply` prints that open connections may continue. Neither `refresh` nor `boot` ends any.
- **Host names are resolved only by `apply` and `refresh`,** there is no periodic refresh. `boot` uses the stored addresses. A host behind a CDN shares its addresses with others, so a rule for one also hits the others.
- **`off` lasts until the next restart** or `boot`.
- **pf filters by address, port and interface,** not by application.
- **`/var/run` is writable by the group `daemon`** on macOS. A process of that group can rename `/var/run/pforte`, and then the next command does not know of a running or interrupted apply.
- **Access control lists are not checked.** The helper checks the owner and the mode of its files, not their ACLs.
- No NAT, port forwarding or traffic shaping, and no Linux or BSD.

## Development

`make` is the only entry point. Everything but `check-pf` and `integration` runs in containers.

```sh
make help        # show the targets
make lint        # Go code, scripts, workflows, licences, and that pfortectl is stdlib-only
make vulncheck   # known vulnerabilities in reachable code
make test        # all tests with the race detector
make build       # darwin binaries for arm64 and amd64 in dist/
make dist        # release archives and SHA256SUMS in dist/
make check-pf    # pfctl parses the sample rules, loads nothing (macOS, after make build)
make golden      # rewrite the golden pf samples, then review the diff
make fresh       # lint, vulncheck, test, build and dist without the layer cache
```

`make integration` changes the firewall and refuses to run anywhere but on a GitHub-hosted macOS runner. See [AGENTS.md](AGENTS.md) for the conventions.

## License

AGPL-3.0-only, see [LICENSE](LICENSE). The program comes with absolutely no warranty. The release archives include the licenses of the software they contain in `THIRD_PARTY_LICENSES`.
