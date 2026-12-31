package main

import (
	"fmt"
	"os"
	"sort"

	"github.com/ybchaabane/detfer/internal/config"
)

func runCompletion(args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("completion requires bash, zsh, or fish"))
	}
	switch args[0] {
	case "bash":
		_, _ = os.Stdout.WriteString(bashCompletion)
	case "zsh":
		_, _ = os.Stdout.WriteString(zshCompletion)
	case "fish":
		_, _ = os.Stdout.WriteString(fishCompletion)
	case "candidates":
		printCompletionCandidates(args[1:])
	default:
		fatal(fmt.Errorf("unknown completion shell %q", args[0]))
	}
}

func printCompletionCandidates(args []string) {
	if len(args) != 1 {
		return
	}
	c, err := loadCompletionConfig()
	if err != nil {
		return
	}
	var names []string
	switch args[0] {
	case "nodes":
		for name := range c.Nodes {
			names = append(names, name)
		}
	case "executors":
		names = configuredExecutors(c)
	case "locations":
		for name := range c.Locations {
			names = append(names, name)
		}
	default:
		return
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Println(name)
	}
}

func loadCompletionConfig() (config.Config, error) {
	path := configPath()
	if _, err := os.Stat(path); err != nil {
		return config.Config{}, err
	}
	return config.Load(path)
}

const bashCompletion = `# bash completion for detfer
_detfer_candidates() {
  detfer completion candidates "$1" 2>/dev/null
}

_detfer_locations() {
  local name
  while IFS= read -r name; do
    [[ -n $name ]] && printf '%s:\n' "$name"
  done < <(_detfer_candidates locations)
}

_detfer() {
  local cur prev cmd
  COMPREPLY=()
  cur=${COMP_WORDS[COMP_CWORD]}
  prev=${COMP_WORDS[COMP_CWORD-1]}
  cmd=${COMP_WORDS[1]}

  if (( COMP_CWORD == 1 )); then
    COMPREPLY=( $(compgen -W 'config setup doctor endpoints plan cp jobs status logs follow wait cancel retry tui gc prune completion version help' -- "$cur") )
    return
  fi

  case $prev in
    --executor)
      COMPREPLY=( $(compgen -W "$(_detfer_candidates executors)" -- "$cur") )
      return
      ;;
    --targets)
      COMPREPLY=( $(compgen -W "$(_detfer_candidates nodes)" -- "$cur") )
      return
      ;;
    --binary)
      COMPREPLY=( $(compgen -f -- "$cur") )
      return
      ;;
    --stream)
      COMPREPLY=( $(compgen -W 'stdout stderr both' -- "$cur") )
      return
      ;;
  esac

  if [[ $cur == -* ]]; then
    case $cmd in
      setup) COMPREPLY=( $(compgen -W '--binary --local-only --targets' -- "$cur") ) ;;
      doctor) COMPREPLY=( $(compgen -W '--local-only --targets' -- "$cur") ) ;;
      plan|endpoints|status|jobs|cancel|retry|wait) COMPREPLY=( $(compgen -W '--json' -- "$cur") ) ;;
      cp) COMPREPLY=( $(compgen -W '--all --bwlimit --checksum --compress --contents --dry-run --exclude --foreground --json --overwrite --verify' -- "$cur") ) ;;
      logs) COMPREPLY=( $(compgen -W '--json --limit --offset --stream' -- "$cur") ) ;;
      follow) COMPREPLY=( $(compgen -W '--stream --timeout' -- "$cur") ) ;;
      wait) COMPREPLY=( $(compgen -W '--json --notify --timeout' -- "$cur") ) ;;
      gc) COMPREPLY=( $(compgen -W '--dry-run --json' -- "$cur") ) ;;
      prune) COMPREPLY=( $(compgen -W '--apply --json' -- "$cur") ) ;;
      tui) COMPREPLY=( $(compgen -W '--executor' -- "$cur") ) ;;
      config) COMPREPLY=( $(compgen -W 'init check' -- "$cur") ) ;;
      completion) COMPREPLY=( $(compgen -W 'bash zsh fish' -- "$cur") ) ;;
    esac
    return
  fi

  case $cmd in
    config)
      COMPREPLY=( $(compgen -W 'init check' -- "$cur") )
      ;;
    completion)
      COMPREPLY=( $(compgen -W 'bash zsh fish' -- "$cur") )
      ;;
    setup|doctor|gc|prune)
      COMPREPLY=( $(compgen -W "$(_detfer_candidates nodes)" -- "$cur") )
      ;;
    plan|cp)
      COMPREPLY=( $(compgen -W "$(_detfer_locations)" -- "$cur") )
      ;;
  esac
}

complete -F _detfer detfer
`

const zshCompletion = `#compdef detfer
_detfer_candidates() {
  detfer completion candidates "$1" 2>/dev/null
}

_detfer() {
  local -a commands nodes executors locations
  commands=(
    'config:write or validate the config file'
    'setup:install the runtime on an executor'
    'doctor:check that an executor is ready'
    'endpoints:list configured nodes and locations'
    'plan:show which node would run a transfer'
    'cp:preview or submit a transfer'
    'jobs:list jobs on executor nodes'
    'status:show a job state and progress'
    'logs:print a job log'
    'follow:stream a job log'
    'wait:wait until a job finishes'
    'cancel:stop a running job'
    'retry:restart a failed job'
    'tui:browse jobs in a terminal UI'
    'gc:find stale jobs and sockets'
    'prune:preview old records and runtimes'
    'completion:print shell completions'
    'version:print the version'
    'help:print help'
  )

  if (( CURRENT == 2 )); then
    _describe 'command' commands
    return
  fi

  case $words[2] in
    config)
      _values 'config command' init check
      ;;
    completion)
      _values 'shell' bash zsh fish
      ;;
    setup|doctor|gc|prune)
      nodes=(${(f)"$(_detfer_candidates nodes)"})
      _describe 'node' nodes
      ;;
    plan|cp)
      locations=(${(f)"$(_detfer_candidates locations)"})
      locations=(${locations[@]/%/:})
      _describe 'location' locations
      ;;
    jobs|tui)
      if [[ $words[CURRENT-1] == --executor ]]; then
        executors=(${(f)"$(_detfer_candidates executors)"})
        _describe 'executor' executors
      fi
      ;;
  esac
}

if [[ ${funcstack[1]} == _detfer ]]; then
  _detfer "$@"
else
  compdef _detfer detfer
fi
`

const fishCompletion = `# fish completion for detfer
function __detfer_candidates
  detfer completion candidates $argv[1] 2>/dev/null
end

function __detfer_locations
  for name in (__detfer_candidates locations)
    printf '%s:\n' $name
  end
end

complete -c detfer -f
complete -c detfer -n '__fish_use_subcommand' -a 'config setup doctor endpoints plan cp jobs status logs follow wait cancel retry tui gc prune completion version help'
complete -c detfer -n '__fish_seen_subcommand_from config' -a 'init check'
complete -c detfer -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
complete -c detfer -n '__fish_seen_subcommand_from setup doctor gc prune' -a '(__detfer_candidates nodes)'
complete -c detfer -n '__fish_seen_subcommand_from plan cp' -a '(__detfer_locations)'
complete -c detfer -n '__fish_seen_subcommand_from jobs tui' -l executor -a '(__detfer_candidates executors)'
complete -c detfer -n '__fish_seen_subcommand_from setup doctor' -l targets -a '(__detfer_candidates nodes)'
complete -c detfer -n '__fish_seen_subcommand_from setup' -l binary -r
complete -c detfer -n '__fish_seen_subcommand_from setup doctor' -l local-only
complete -c detfer -n '__fish_seen_subcommand_from cp' -l dry-run -l verify -l overwrite -l contents -l foreground -l json -l compress -l checksum -l all
complete -c detfer -n '__fish_seen_subcommand_from plan endpoints status jobs cancel retry wait gc prune logs' -l json
`
