# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 Jan Černý
#
# Completion of pforte and pfortectl for zsh, printed by "pforte completion zsh".
# Load it in ~/.zshrc after compinit:
#   eval "$(pforte completion zsh)"
# It only looks at file names, it never runs pfortectl or sudo.
# cmd/pfortectl/completion_test.go compares _pfortectl with the commands of the program and relies on
# the layout below: one command per line, and one branch per command that takes something.

_pforte() {
  local curcontext=$curcontext state state_descr line expl
  local -A opt_args
  local -a subcommands=(
    'completion:print the completion script of a shell'
    'help:show the help'
    'version:show version, license and source'
  )
  _arguments -C \
    '(1 2)--draft=[open this draft instead of the default one]:draft:_files -g "*.json"' \
    '(--draft)1:command:->command' \
    '(--draft)2:argument:->argument'
  case $state in
    command)
      _describe command subcommands
      ;;
    argument)
      if [[ $line[1] == completion ]]; then
        _wanted shells expl shell compadd zsh
      else
        _message 'no more arguments'
      fi
      ;;
  esac
}

# The helper is normally not on the PATH. zsh finds this function also for a full path and behind sudo.
_pfortectl() {
  local curcontext=$curcontext state state_descr line
  local -A opt_args
  local -a subcommands=(
    'check:validate a draft and print its pf rules (no root needed)'
    'apply:load a draft, keep it only if you confirm it within 30 seconds'
    'status:show the state of pf, the loaded rules and other anchors'
    'refresh:resolve the host names of the confirmed rules again'
    'boot:load the confirmed rules'
    'off:take the rules out of pf until the next restart'
    'install:install the root helper and the LaunchDaemon'
    'uninstall:remove the rules and everything that install wrote'
    'version:show version, license and source'
    'help:show the help'
  )
  _arguments -C '1:command:->command' '*::argument:->argument'
  case $state in
    command)
      _describe command subcommands
      ;;
    argument)
      case $words[1] in
        check)
          _arguments '1:draft:_files -g "*.json"'
          ;;
        apply)
          _arguments \
            '--sha256=[accept only a file with this hash]:SHA-256 in hex:' \
            '--json[print events for programs]' \
            '1:draft:_files -g "*.json"'
          ;;
        status)
          _arguments '--json[print JSON]'
          ;;
        boot)
          _arguments '--startup[only if nothing was loaded since the restart]'
          ;;
        install)
          _arguments '--yes[skip the question]'
          ;;
        uninstall)
          _arguments '--yes[skip the question]'
          ;;
        *)
          _message 'no more arguments'
          ;;
      esac
      ;;
  esac
}

compdef _pforte pforte
compdef _pfortectl pfortectl
