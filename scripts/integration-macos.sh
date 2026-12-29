#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Tests the installed pfortectl as root with the real pf, launchd and countdown. It changes the
# firewall, /etc/hosts, lo0 and the owner of /usr/local, so it runs only on a macOS runner of GitHub,
# which is thrown away afterwards. Never set the variables below by hand to run it somewhere else.
# Usage: integration-macos.sh <directory with the binaries>   (make integration)
# Prints PASS or FAIL for every check and what pf says after a failure. Exits with 0 when all passed,
# 1 when not, 2 when it refuses to run. Takes about 2 minutes. Runs under macOS /bin/bash 3.2.
#
# All traffic stays inside the machine: documentation addresses are added to lo0, nc listens there, and
# the rules match nothing else, so the runner keeps its network. The pf of macOS filters lo0.
if [ "${GITHUB_ACTIONS:-}" != true ] || [ "${RUNNER_ENVIRONMENT:-}" != github-hosted ] || [ "$(uname -s)" != Darwin ]; then
    echo "integration: refused, this changes the firewall and runs only on a GitHub-hosted macOS runner" >&2
    exit 2
fi
set -u # without pipefail: grep -q ends early, and the command before it would count as failed

die() { printf 'integration: %s\n' "$1" >&2; exit 2; }

[ "$#" -eq 1 ] || die "usage: integration-macos.sh <directory with the binaries>"
case $(uname -m) in
    arm64) program="$1/pfortectl-darwin-arm64" ;;
    x86_64) program="$1/pfortectl-darwin-amd64" ;;
    *) die "unknown architecture $(uname -m)" ;;
esac
[ -x "$program" ] || die "$program is missing or not executable"
sudo -n true || die "needs sudo without a password"

readonly helper=/usr/local/libexec/pfortectl anchor=com.apple/900.pforte
readonly label=io.github.jc3rny.pforte plist=/Library/LaunchDaemons/io.github.jc3rny.pforte.plist
readonly v4=192.0.2.10 v4_new=192.0.2.11 v6=2001:db8::10 name=pforte-integration.example.com
readonly web=8443 keep=8444 # ports: web is blocked by the rules, keep is allowed
work=$(mktemp -d "${RUNNER_TEMP:?}/pforte.XXXXXX") || exit 2
readonly work
passed=0 failed=0 apply_pid='' token=''

# --- what pf and pfortectl say ---

pf() { sudo -n /sbin/pfctl "$@" 2>/dev/null; }
pf_enabled() { pf -s info | grep '^Status: ' | cut -d ' ' -f 2; }
tables() { pf -a "$anchor" -s Tables | awk '{ print $1 }'; }
# Rules and tables of the anchor as text, empty when there are none.
anchor_text() {
    local table
    pf -a "$anchor" -s rules
    for table in $(tables); do
        printf '%s:' "$table"
        pf -a "$anchor" -t "$table" -T show | sort | tr -s ' \n' ' '
        echo
    done
}
ctl() { sudo -n "$helper" "$@"; }
# status <jq expression>: whether it is true for the output of status --json.
status() { ctl status --json >"$work/status.json" && jq -e "$1" "$work/status.json" >/dev/null; }
packets() { ctl status --json | jq --arg id "$1" '[.rules[] | select(.id == $id).packets] | add // 0'; }
connects() { /usr/bin/nc -z -G 3 "$1" "$2" >/dev/null 2>&1; }
# idle: no pfortectl is running, neither a command nor a watchdog nor the LaunchDaemon.
idle() { ! sudo -n pgrep -f "^$helper " >/dev/null; }
token_known() { [ -n "$token" ] && pf -s References | grep -qw -- "$token"; }

diagnose() {
    echo "::group::pf and pforte"
    local table
    for show in info rules References states; do
        printf -- '--- pfctl -s %s\n' "$show"
        sudo -n /sbin/pfctl -s "$show" 2>&1 | head -60
    done
    printf -- '--- pfctl -v -s Anchors\n'
    sudo -n /sbin/pfctl -v -s Anchors 2>&1
    for show in rules Tables labels; do
        printf -- '--- pfctl -a %s -s %s\n' "$anchor" "$show"
        sudo -n /sbin/pfctl -a "$anchor" -s "$show" 2>&1
    done
    for table in $(tables); do
        printf -- '--- pfctl -a %s -t %s -T show\n' "$anchor" "$table"
        sudo -n /sbin/pfctl -a "$anchor" -t "$table" -T show 2>&1
    done
    for file in "$work/apply.log" "$work/status.json" /var/log/pforte.log; do
        printf -- '--- %s\n' "$file"
        sudo -n cat "$file" 2>&1
    done
    echo "::endgroup::"
}

# --- the frame of the checks ---

# verdict <exit code> <title>: counts a check and prints its result.
verdict() {
    if [ "$1" -eq 0 ]; then
        passed=$((passed + 1))
        printf 'PASS %s\n' "$2"
        return
    fi
    failed=$((failed + 1))
    printf 'FAIL %s\n' "$2"
    diagnose
}
# no <reason>: explains and fails, for "condition || no reason || return".
no() { printf '     not as expected: %s\n' "$1"; return 1; }
# wait_for <seconds> <command>...: until the command succeeds.
wait_for() {
    local end=$((SECONDS + $1))
    shift
    until "$@"; do
        [ "$SECONDS" -lt "$end" ] || return 1
        sleep 0.5
    done
}

# --- apply in the background, with the pipe for the answer kept open ---

asked_or_ended() { grep -q '^The new rules are active for 30 seconds' "$work/apply.log" || ! kill -0 "$apply_pid" 2>/dev/null; }
# start_apply <draft>: returns when the rules are loaded and pfortectl asks.
start_apply() {
    ctl apply "$work/$1.json" <"$work/answer" >"$work/apply.log" 2>&1 3>&- &
    apply_pid=$!
    wait_for 30 asked_or_ended
    grep -q '^The new rules are active for 30 seconds' "$work/apply.log" || no "apply did not load the rules"
}
# end_apply <exit code>: waits until apply has ended.
end_apply() {
    local code=0
    wait "$apply_pid" || code=$?
    [ "$code" -eq "$1" ] || no "apply ended with $code instead of $1: $(cat "$work/apply.log")"
}
confirm_apply() {
    start_apply "$1" || return
    echo yes >&3
    end_apply 0 || return
    status '.loaded == "confirmed" and .has_confirmed and .last_apply.outcome == "confirmed"' || no "status does not show the confirmed rules"
}

# --- preparation and cleanup ---

# set_host <address>: what the host name in the rules resolves to.
set_host() {
    { cat "$work/hosts" && printf '\n%s %s\n' "$1" "$name"; } | sudo -n tee /etc/hosts >/dev/null
    sudo -n dscacheutil -flushcache
    sudo -n killall -HUP mDNSResponder
    wait_for 15 host_is "$1" || no "$name does not resolve to $1"
}
host_is() { dscacheutil -q host -a name "$name" | grep -qx "ip_address: $1"; }

draft() { printf '{"version": 1, "rules": [%s]}\n' "$2" >"$work/$1.json"; }

prepare() {
    mkfifo "$work/answer"
    exec 3<>"$work/answer" # open for writing until the end, so that apply never sees EOF
    cp /etc/hosts "$work/hosts"
    for dir in /usr/local /usr/local/libexec; do
        [ ! -d "$dir" ] || stat -f '%u:%g %Lp %N' "$dir" >>"$work/places"
    done
    draft base '
        {"id": "web", "direction": "out", "action": "block", "protocol": "tcp", "remote": ["'$name'", "'$v6'"], "ports": ["'$web'"]},
        {"id": "keep", "direction": "out", "action": "pass", "protocol": "tcp", "remote": ["'$v4'", "'$v6'"], "ports": ["'$keep'"]}'
    draft next '{"id": "other", "direction": "out", "action": "block", "protocol": "tcp", "remote": ["'$v4'"], "ports": ["'$keep'"]}'
    draft all '{"id": "all", "direction": "out", "action": "block", "remote": ["'$v4'", "'$v6'"]}'
    sudo -n ifconfig lo0 alias "$v4/32" || die "cannot add $v4 to lo0"
    sudo -n ifconfig lo0 inet6 "$v6/128" alias || die "cannot add $v6 to lo0"
    set_host "$v4" || die "cannot prepare the host name"
    for port in "$web" "$keep"; do
        /usr/bin/nc -d -l -k "$v4" "$port" >/dev/null 2>&1 3>&- &
        /usr/bin/nc -d -l -k "$v6" "$port" >/dev/null 2>&1 3>&- &
    done
    for port in "$web" "$keep"; do
        wait_for 10 connects "$v4" "$port" || die "$v4 port $port does not answer"
        wait_for 10 connects "$v6" "$port" || die "$v6 port $port does not answer"
    done
}

cleanup() {
    trap - EXIT
    exec 3>&-
    sudo -n pkill -9 -f "^$helper "
    [ ! -x "$helper" ] || ctl uninstall --yes >/dev/null 2>&1
    pf -a "$anchor" -F rules
    sudo -n cp "$work/hosts" /etc/hosts
    sudo -n ifconfig lo0 -alias "$v4"
    sudo -n ifconfig lo0 inet6 "$v6" -alias
    while read -r owner mode dir; do
        sudo -n chown "$owner" "$dir"
        sudo -n chmod "$mode" "$dir"
    done <"$work/places"
    for job in $(jobs -p); do kill "$job"; done
    rm -rf "$work"
} 2>/dev/null

# --- the checks, in this order, because each one starts from the state the one before left ---

# The images of the runners may give /usr/local to the user of the runner, for Homebrew. pfortectl
# must refuse that, so it is tested here and then repaired in the open.
refuses_unsafe_place() {
    local made=''
    [ -d /usr/local/libexec ] || { sudo -n mkdir /usr/local/libexec && made=yes; }
    sudo -n chmod g+w /usr/local/libexec
    if sudo -n "$program" install --yes || [ -e "$helper" ]; then
        no "it installed into a directory that others can change"
        return
    fi
    [ -z "$made" ] || sudo -n rmdir /usr/local/libexec # install has to make it
}

repair_places() {
    echo "Before:" && ls -ld /usr/local /usr/local/libexec 2>/dev/null
    for dir in /usr/local /usr/local/libexec; do
        [ -d "$dir" ] || continue
        sudo -n chown root:wheel "$dir"
        sudo -n chmod go-w "$dir"
    done
    echo "Now owned by root, until the end of this script:" && ls -ld /usr/local /usr/local/libexec 2>/dev/null
}

daemon_ended() { sudo -n launchctl print "system/$label" 2>/dev/null | grep -q 'last exit code = 0'; }
install_works() {
    sudo -n "$program" install --yes || no "install failed" || return
    [ "$(stat -f '%u %Lp' "$helper")" = "0 755" ] || no "the helper does not belong to root with mode 755" || return
    [ "$(stat -f '%u %Lp' "$plist")" = "0 644" ] || no "the plist does not belong to root with mode 644" || return
    wait_for 20 daemon_ended || no "the LaunchDaemon did not run or failed" || return
    sudo -n "$program" install --yes || no "the second install failed" || return
    [ -z "$(anchor_text)" ] || no "install loaded rules"
}

rule_works() {
    local before after
    before=$(packets web)
    connects "$v4" "$web" && { no "$v4 port $web still answers"; return; }
    connects "$v6" "$web" && { no "$v6 port $web still answers"; return; }
    connects "$v4" "$keep" || no "$v4 port $keep must not be blocked" || return
    after=$(packets web)
    [ "$after" -gt "$before" ] || no "the counter of the rule stayed at $before" || return
    status '.pf.enabled and .pf.holds_reference and .pf.anchor_point and .apply_pending and .loaded == "different"' ||
        no "status does not show the waiting apply" || return
    token_known || no "pf does not list the reference"
}

second_apply_refused() {
    local output code=0
    output=$(ctl apply "$work/next.json" </dev/null 2>&1) || code=$?
    [ "$code" -eq 1 ] || no "it ended with $code instead of 1: $output" || return
    case $output in *"another pfortectl command"*) ;; *) no "another reason: $output" ;; esac
}

expiry_restores_nothing_loaded() {
    end_apply 3 || return
    [ $((SECONDS - loaded_at)) -ge 25 ] || no "it ended before the 30 seconds were over" || return
    [ -z "$(anchor_text)" ] || no "the anchor is not empty" || return
    [ "$(pf_enabled)" = "$enabled_before" ] || no "pf was $enabled_before before" || return
    token_known && { no "the reference was not given back"; return; }
    connects "$v4" "$web" || no "$v4 port $web is still blocked"
}

boot_restores_confirmed() {
    confirm_apply base || return
    local before
    before=$(anchor_text)
    pf -a "$anchor" -F rules
    pf -a "$anchor" -F Tables
    status '.loaded == "nothing"' || no "the anchor could not be emptied" || return
    connects "$v4" "$web" || no "the port is blocked without rules" || return
    ctl boot || no "boot failed" || return
    [ "$(anchor_text)" = "$before" ] || no "the rules or tables differ" || return
    status '.loaded == "confirmed"' || no "status does not show the confirmed rules" || return
    connects "$v4" "$web" && { no "the port is not blocked"; return; }
    return 0
}

is_restored() { [ "$(anchor_text)" = "$previous" ] && idle; }
kill_rolls_back() {
    start_apply next || return
    [ "$(anchor_text)" != "$previous" ] || no "the new rules are not loaded" || return
    sudo -n pkill -9 -f "^$helper apply " || no "the foreground process was not found" || return
    wait "$apply_pid"
    wait_for 20 is_restored || no "the previous rules are not back after 20 seconds" || return
    status '.loaded == "confirmed" and (.apply_pending | not) and .last_apply.outcome == "rolled_back"' || no "status does not show the rollback"
}

expiry_restores_confirmed() {
    start_apply next || return
    [ "$(anchor_text)" != "$previous" ] || no "the new rules are not loaded" || return
    end_apply 3 || return
    is_restored || no "the rules or tables differ" || return
    [ "$(pf_enabled)" = Enabled ] || no "pf is disabled" || return
    status '.loaded == "confirmed" and .pf.holds_reference' || no "status does not show the confirmed rules"
}

# Open question of the design: "load anchor" in /etc/pf.conf may empty the anchors below com.apple.
survives_pf_conf() {
    sudo -n /sbin/pfctl -f /etc/pf.conf || no "pf did not load /etc/pf.conf" || return
    [ "$(anchor_text)" = "$previous" ] || no "loading /etc/pf.conf removed or changed the rules of pforte" || return
    connects "$v4" "$web" && { no "the rules are there but have no effect"; return; }
    return 0
}

refresh_works() {
    set_host "$v4_new" || return
    ctl refresh || no "refresh failed" || return
    pf -a "$anchor" -t r_web -T show | grep -qw "$v4_new" || no "the new address is not in the table" || return
    pf -a "$anchor" -t r_web -T show | grep -qw "$v4" && { no "the old address is still in the table"; return; }
    connects "$v4" "$web" || no "the old address is still blocked"
}

status_is_complete() {
    status '.version == 1 and .pf.enabled and .pf.holds_reference and .pf.anchor_point
        and .loaded == "confirmed" and .has_confirmed and (.apply_pending | not) and .problems == []
        and ([.rules[].id] == ["web", "keep"]) and .hosts[0].name == "'$name'" and .hosts[0].addresses == ["'$v4_new'"]' ||
        no "see status.json below"
}

open_states() { pf -s states | grep -F -e "$v4:$keep" -e "${v6}[$keep]"; }
both_open() { open_states | grep -qF "$v4:$keep" && open_states | grep -qF "${v6}[$keep]"; }
block_ends_connections() {
    /usr/bin/nc -d "$v4" "$keep" >/dev/null 2>&1 3>&- &
    /usr/bin/nc -d "$v6" "$keep" >/dev/null 2>&1 3>&- &
    wait_for 10 both_open || no "pf has no state for the open connections" || return
    confirm_apply all || return
    grep -q 'may continue' "$work/apply.log" && { no "$(cat "$work/apply.log")"; return; }
    [ -z "$(open_states)" ] || no "still open: $(open_states)" || return
    connects "$v6" "$keep" && { no "$v6 port $keep still answers"; return; }
    return 0
}

off_works() {
    token=$(sudo -n cat /var/run/pforte/token)
    token_known || no "there was no reference before" || return
    ctl off || no "off failed" || return
    [ -z "$(anchor_text)" ] || no "the anchor is not empty" || return
    token_known && { no "the reference was not given back"; return; }
    [ "$(pf_enabled)" = "$enabled_before" ] || no "pf was $enabled_before before" || return
    status '.loaded == "nothing" and .switched_off and .has_confirmed' || no "status does not show it" || return
    connects "$v4" "$keep" || no "$v4 port $keep is still blocked"
}

# Someone enabled pf with a plain "pfctl -e", without a reference. off must not take that away.
off_keeps_plain_enable() {
    pf -e # fails when pf is enabled already
    [ "$(pf_enabled)" = Enabled ] || no "pfctl -e did not enable pf" || return
    confirm_apply all || return
    ctl off || no "off failed" || return
    [ -z "$(anchor_text)" ] || no "the anchor is not empty" || return
    [ "$(pf_enabled)" = Enabled ] || no "off disabled pf, although someone else had enabled it"
}

# macOS empties /var/run at a restart and pf starts without the rules.
daemon_loads_rules() {
    sudo -n rm -rf /var/run/pforte
    sudo -n launchctl kickstart "system/$label" || no "launchd did not start the daemon" || return
    wait_for 45 status '.loaded == "confirmed" and .pf.enabled and .pf.holds_reference' || no "the rules are not loaded" || return
    wait_for 10 idle || no "the daemon does not end"
}

uninstall_leaves_nothing() {
    token=$(sudo -n cat /var/run/pforte/token)
    token_known || no "there was no reference before" || return
    ctl uninstall --yes || no "uninstall failed" || return
    for path in "$helper" "$plist" /etc/pforte /var/run/pforte /var/log/pforte.log; do
        [ ! -e "$path" ] || no "$path is still there" || return
    done
    sudo -n launchctl print "system/$label" >/dev/null 2>&1 && { no "launchd still knows the daemon"; return; }
    [ -z "$(anchor_text)" ] || no "the anchor is not empty" || return
    token_known && { no "the reference was not given back"; return; }
    [ "$(pf_enabled)" = "$enabled_before" ] || no "pf was $enabled_before before" || return
    connects "$v4" "$web" || no "$v4 port $web is still blocked"
}

check_rules() {
    start_apply base; verdict $? "apply loads the rules and asks"
    loaded_at=$SECONDS
    token=$(sudo -n cat /var/run/pforte/token)
    rule_works; verdict $? "a rule blocks a connection that worked before, and counts it"
    second_apply_refused; verdict $? "a second apply at the same time is refused"
    diagnose # once in any case: the output of the real pfctl that pfortectl has to understand
    expiry_restores_nothing_loaded; verdict $? "without a confirmation the empty anchor and the state of pf are back"

    boot_restores_confirmed; verdict $? "confirmed rules come back with boot after the anchor was emptied"
    previous=$(anchor_text)
    kill_rolls_back; verdict $? "SIGKILL of the foreground process rolls back"
    expiry_restores_confirmed; verdict $? "without a confirmation the previous rules and tables are back"
    survives_pf_conf; verdict $? "the rules stay when /etc/pf.conf is loaded again"
    ctl boot # whatever happened to them
    refresh_works; verdict $? "refresh replaces the addresses in the table"
    status_is_complete; verdict $? "status --json is complete"
    block_ends_connections; verdict $? "a new block rule ends open connections, IPv4 and IPv6"
    off_works; verdict $? "off empties the anchor and gives the reference back"
    off_keeps_plain_enable; verdict $? "off keeps pf enabled when it was enabled with pfctl -e before"
    [ "$enabled_before" = Enabled ] || pf -d # as before the check
    daemon_loads_rules; verdict $? "the LaunchDaemon loads the confirmed rules after a restart (simulated)"
    uninstall_leaves_nothing; verdict $? "uninstall leaves nothing behind"
}

: >"$work/places"
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
sw_vers
prepare
enabled_before=$(pf_enabled)
echo "pf is $enabled_before before the test"

refuses_unsafe_place; verdict $? "install refuses a place that others can change"
repair_places
install_works; verdict $? "install puts the helper and the LaunchDaemon in place, twice"
if [ -x "$helper" ]; then
    check_rules
else
    echo "The other checks need the installed helper and did not run."
fi

printf 'integration: %d passed, %d failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
