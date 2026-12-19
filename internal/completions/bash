_kmonad_device_manager() {
  local words
  case "${COMP_WORDS[1]}" in
    --doctor) words="--doctor --help --json" ;;
    --status) words="--help --json --status" ;;
    ps) words="--help --json" ;;
    devices) words="--help --json --tree" ;;
    manager) words="--help --json get" ;;
    snapshot) words="--help --json" ;;
    events) words="--after --help --json --server subscribe" ;;
    identify) words="--help --json --timeout cancel start status" ;;
    inputscan) words="--help --json --timeout cancel get probe status" ;;
    validate) words="--help --json file model" ;;
    apply) words="--help --id --idempotency-key --json --name --revision" ;;
    config) words="--help --idempotency-key --json --name adopt create delete disable enable export list read update" ;;
    --completion) words="--completion --help --json bash fish zsh" ;;
    --version) words="--help --json --version" ;;
    --help) words="--help --json" ;;
    help) words="--help --json" ;;
    *) words="--completion --doctor --help --json --status --version -h apply config devices events help identify inputscan manager ps snapshot validate" ;;
  esac
  COMPREPLY=( $(compgen -W "$words" -- "${COMP_WORDS[COMP_CWORD]}") )
}
complete -o default -F _kmonad_device_manager kmonad-device-manager
