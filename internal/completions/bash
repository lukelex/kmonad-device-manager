_kmonad_device_manager() {
  local current previous
  current="${COMP_WORDS[COMP_CWORD]}"
  previous="${COMP_WORDS[COMP_CWORD - 1]}"

  case "$previous" in
    events)
      COMPREPLY=( $(compgen -W 'subscribe' -- "$current") )
      return
      ;;
    devices)
      COMPREPLY=( $(compgen -W '--tree --json' -- "$current") )
      return
      ;;
    --completion)
      COMPREPLY=( $(compgen -W 'bash zsh fish' -- "$current") )
      return
      ;;
  esac

  if [[ "${COMP_WORDS[1]}" == events && "${COMP_WORDS[2]}" == subscribe ]]; then
    COMPREPLY=()
    case "$previous" in --server|--after) return ;; esac
    COMPREPLY=( $(compgen -W '--after --server --json' -- "$current") )
    return
  fi

  if [[ "${COMP_WORDS[1]}" == "config" ]]; then
    if [[ "${COMP_WORDS[2]}" == adopt ]]; then
      COMPREPLY=()
      if (( COMP_CWORD >= 5 )); then
        COMPREPLY=( $(compgen -W '--name --idempotency-key --json' -- "$current") )
      fi
      return
    fi
    COMPREPLY=( $(compgen -W 'list read export create update enable disable delete adopt --idempotency-key' -- "$current") )
    return
  fi

  if [[ "${COMP_WORDS[1]}" == "inputscan" ]]; then
    COMPREPLY=( $(compgen -W 'get probe status cancel' -- "$current") )
    return
  fi

  COMPREPLY=( $(compgen -W '--doctor --help -h --completion --version --status --json --idempotency-key ps devices manager snapshot events identify inputscan validate apply config' -- "$current") )
}

complete -F _kmonad_device_manager kmonad-device-manager
