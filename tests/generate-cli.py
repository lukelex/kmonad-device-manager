"""Regenerate CLI references and completion assets from the executable's catalog."""
import json
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[1]
help_doc = json.loads(subprocess.check_output(
    ['go', 'run', './cmd/kmonad-device-manager', '--help', '--json'], cwd=ROOT))
commands = help_doc['commands']


def replace(text, start, end, body):
    left = text.index(start) + len(start)
    return text[:left] + body + text[text.index(end, left):]


wiki = ROOT / 'wiki/Command-Reference.md'
manual = ROOT / 'docs/kmonad-device-manager.1'
md, man = wiki.read_text(), manual.read_text()
rows = ['| Command | Invocation | Purpose |', '|---|---|---|']
index, synopsis = [], []
extra_md, extra_man = [], []
choices = {}
for cmd in commands:
    name, usage, summary = cmd['name'], cmd['invocation'], cmd['summary']
    anchor = name.replace(' ', '-')
    escaped = usage.replace('|', r'\|')
    rows.append(f'| [{name}](#{anchor}) | `{escaped}` | {summary} |')
    index.append(f'.TP\n.B {name}\n{summary}')
    synopsis.append(f'.PP\n.B {usage}')
    # Retain hand-written operational guidance for the original command groups.
    if cmd.get('generated'):
        details = [(x['name'], x['description']) for x in cmd.get('arguments', [])]
        details += [(x['syntax'], x['description']) for x in cmd['options']]
        extra_md.extend([f'## {name.capitalize()}', '', f'`{usage}`', '', cmd['description'], ''])
        extra_man.extend([f'.SS {name.upper()}', f'.B {usage}', '.PP', cmd['description']])
        for field, desc in details:
            extra_md.append(f'- `{field}`: {desc}')
            extra_man.extend(['.TP', f'.B {field}', desc])
        extra_md.extend(['', cmd['json_output'], '', '```sh', *cmd['examples'], '```', ''])
        extra_man.extend(['.PP', cmd['json_output'], '.EX', *cmd['examples'], '.EE'])
    if name == 'service':
        continue
    root = usage.split()[1]
    if root == '{-h|--help}':
        root = '--help'
    words = choices.setdefault(root, set())
    words.update(re.findall(r'(?:^|[{|] )([a-z]+)\b', usage.split(' ', 2)[-1]))
    words.update(re.findall(r'--[a-z-]+', usage))
    if 'MODEL_FILE' in usage or 'KBD_FILE' in usage:
        words.add('-')
    words.add('--help')

md = replace(md, '## Command index\n', '## Global output option', '\n'+'\n'.join(rows)+'\n\n')
man = replace(man, '.SH SYNOPSIS\n', '.SH DESCRIPTION', '\n'.join(synopsis)+'\n')
man = replace(man, '.SH COMMAND INDEX\n', '.SH COMMANDS', '\n'.join(index)+'\n')
for path, text, marker, end, lines in [
        (wiki, md, '<!-- Generated commands -->', '## Exit statuses', extra_md),
        (manual, man, r'.\" Generated commands', '.SH CONFIGURATION', extra_man)]:
    if marker not in text:
        text = text.replace(end, marker+'\n'+end, 1)
    path.write_text(replace(text, marker+'\n', end, '\n'.join(lines)+'\n'))

for key in ('--completion', 'completion'):
    if key in choices:
        choices[key].update(['bash', 'zsh', 'fish'])
choices['runtime'].update(['status', 'layers', 'base', 'lock', 'unlock', 'toggle-lock', 'term'])
choices['settings'].update(['get', 'set', 'reset', 'reset-state', 'export', 'import'])
roots = ' '.join(sorted(set(choices) | {'--json', '-h'}))
bash = ['_kmonad_device_manager() {', '  local words', '  case "${COMP_WORDS[1]}" in']
zsh = ['#compdef kmonad-device-manager', 'local -a candidates', 'case "$words[2]" in']
fish = []
for root, values in choices.items():
    opts = ' '.join(sorted(values))
    bash.append(f'    {root}) words="{opts}" ;;')
    zsh.append(f'  {root}) candidates=({opts}) ;;')
    for word in sorted(values):
        option = '-l '+word[2:] if word.startswith('--') else "-a '-'" if word == '-' else '-a '+word
        fish.append(f"complete -c kmonad-device-manager -n '__fish_seen_subcommand_from {root}' {option}")
for word in roots.split():
    option = '-l '+word[2:] if word.startswith('--') else '-s h' if word == '-h' else "-a '-'" if word == '-' else '-a '+word
    fish.append(f"complete -c kmonad-device-manager -n '__fish_use_subcommand' {option}")
bash.extend([f'    *) words="{roots}" ;;', '  esac',
             '  COMPREPLY=( $(compgen -W "$words" -- "${COMP_WORDS[COMP_CWORD]}") )',
             '}', 'complete -o default -F _kmonad_device_manager kmonad-device-manager'])
zsh.extend([f'  *) candidates=({roots}) ;;', 'esac', 'compadd -- $candidates || _files'])
for shell, lines, filename in [('bash', bash, 'kmonad-device-manager.bash'),
                               ('fish', fish, 'kmonad-device-manager.fish'),
                               ('zsh', zsh, '_kmonad-device-manager')]:
    content = '\n'.join(lines)+'\n'
    (ROOT/'internal/completions'/shell).write_text(content)
    (ROOT/'completions'/filename).write_text(content)
