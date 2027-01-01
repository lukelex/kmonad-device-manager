_kmonad_device_manager() {
  local words
  case "${COMP_WORDS[1]}" in
    --doctor) words="--doctor --help --json" ;;
    --status) words="--help --json --status" ;;
    ps) words="--help --json" ;;
    devices) words="--help --json --tree" ;;
    manager) words="--help --json get" ;;
    settings) words="--help --json export get import reset reset-state set" ;;
    runtime) words="--help --json base layers lock status term toggle-lock unlock" ;;
    snapshot) words="--help --json" ;;
    events) words="--after --cursor --help --json --server subscribe" ;;
    identify) words="--help --json --timeout cancel start status" ;;
    inputscan) words="--help --json --timeout cancel get probe status" ;;
    validate) words="- --help --json file model" ;;
    apply) words="- --help --id --idempotency-key --json --name --revision" ;;
    config) words="- --help --idempotency-key --json --name --revision --to adopt create delete diff disable enable export file get history list model read rollback update validate" ;;
    --completion) words="--completion --help --json bash fish zsh" ;;
    --version) words="--help --json --version" ;;
    --help) words="--help --json" ;;
    help) words="--help --json" ;;
    doctor) words="--help --json" ;;
    status) words="--help --json" ;;
    version) words="--help --json" ;;
    completion) words="--help --json bash fish zsh" ;;
    device) words="--help --json --timeout --tree --wait get identify list probe scan" ;;
    operation) words="--help --json --timeout cancel get list wait" ;;
    watch) words="--help --json" ;;
    *) words="--completion --doctor --help --json --status --version -h apply completion config device devices doctor events help identify inputscan manager operation ps runtime settings snapshot status validate version watch" ;;
  esac
  COMPREPLY=( $(compgen -W "$words" -- "${COMP_WORDS[COMP_CWORD]}") )
}
complete -o default -F _kmonad_device_manager kmonad-device-manager
