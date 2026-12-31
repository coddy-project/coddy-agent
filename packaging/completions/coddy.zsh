#compdef coddy
#
# zsh completion for coddy
#
# Keep the command list in sync with printUsage() in cmd/coddy/main.go.

_coddy() {
    local -a commands
    commands=(
        'cli:interactive console TUI'
        'acp:Agent Client Protocol server on stdio'
        'serve:run every subsystem enabled in config.yaml'
        'desktop:open Coddy as a window on this machine'
        'sessions:manage stored sessions'
        'workspace:manage the saved workspace group'
        'skills:manage skills'
        'product:manage product distributions'
        'extensions:manage extension ZIPs and views'
        'plugin:manage plugins and marketplaces'
        'mcp:list and trust MCP servers'
        'providers:manage provider credentials'
        'rules:list project rules'
        'agents:list and trust subagents'
        'hooks:list and trust lifecycle hooks'
        'docs:read and search the built-in documentation'
        'update:install the latest release'
        'help:print the command list or the usage of one command'
    )

    _arguments -C \
        '(-h --help)'{-h,--help}'[print the command list]' \
        '(-v --version)'{-v,--version}'[print the version]' \
        '(-c --continue)'{-c,--continue}'[continue the latest session here]' \
        '(-p --prompt)'{-p,--prompt}'[run one prompt and exit (- reads it from stdin)]:prompt:' \
        '(-i --prompt-file)'{-i,--prompt-file}'[run one prompt read from a file (- for stdin)]:prompt file:_files' \
        '--no-stdin[one-shot run: do not attach piped stdin]' \
        '--ephemeral[one-shot run: delete its session when the run ends]' \
        '--workspace-group[use the saved group for new local sessions]' \
        '--resume[pick a session to resume]' \
        '1: :->command' \
        '*:: :->argument'

    case $state in
        command)
            _describe -t commands 'coddy command' commands
            ;;
        argument)
            case $words[1] in
                workspace)
                    if (( CURRENT == 2 )); then
                        _values 'subcommand' set show forget
                    else
                        _arguments '--cwd[project directory]:directory:_files -/' '--home[agent state directory]:directory:_files -/' '--file[group JSON file]:file:_files'
                    fi
                    ;;
                sessions)
                    case $words[2] in
                        list)
                            _arguments \
                                '--cwd[only sessions saved with this directory]:directory:_files -/' \
                                '--origin[only sessions of one surface]:origin:(local gateway print)' \
                                '--sessions-dir[sessions root]:directory:_files -/' \
                                '--format[output format]:format:(text json)'
                            ;;
                        show)
                            _arguments '--sessions-dir[sessions root]:directory:_files -/' '--format[output format]:format:(text json)'
                            ;;
                        update)
                            _arguments '--sessions-dir[sessions root]:directory:_files -/' '--format[output format]:format:(text json)' \
                                '--title[session title]:title:' '--tags[replace tags, comma separated]:tags:' \
                                '--archived[archive state]:state:(true false)'
                            ;;
                        delete)
                            _arguments '--sessions-dir[sessions root]:directory:_files -/' '--format[output format]:format:(text json)' '--yes[confirm deletion]'
                            ;;
                        export)
                            _arguments '--sessions-dir[sessions root]:directory:_files -/' '--format[export format]:format:(md html json jsonl zip)' \
                                '--out[output file]:file:_files' '--no-tools[omit tool calls]' '--no-thinking[omit thinking]'
                            ;;
                        import)
                            _arguments '(-p --project)'{-p,--project}'[target project]:project folder:_files -/' '--sessions-dir[sessions root]:directory:_files -/' ':archive:_files' ;;
                        *) _values 'subcommand' list show update delete export import ;;
                    esac
                    ;;
                skills)   _values 'subcommand' list enable disable add sync remove ;;
                product) _values 'subcommand' install run rollback export import ;;
                extensions) _values 'subcommand' list validate install enable disable remove view ;;
                plugin)
                    if (( CURRENT == 3 )) && [[ $words[2] == marketplace ]]; then
                        _values 'marketplace subcommand' add list update remove trust untrust
                    elif (( CURRENT == 2 )); then
                        _values 'subcommand' marketplace install update remove enable disable list
                    fi
                    ;;
                mcp)          _values 'subcommand' list trust untrust oauth ;;
                agents|hooks) _values 'subcommand' list trust untrust ;;
                providers)
                    if (( CURRENT > 3 )); then
                        _arguments \
                            '--type[login: type of a provider config.yaml does not list yet]:type:(neuraldeep opencode codex devin kimi)' \
                            '--browser[neuraldeep: loopback browser callback instead of the device flow]' \
                            '--device[neuraldeep: the device flow, which is the default]' \
                            '--devin-cli[devin: use the login devin auth login already holds]' \
                            '--no-config[login: do not add the provider and its models to config.yaml]' \
                            '--api-key[opencode: service account key, or - for a secret prompt]:key:' \
                            '--api-base[neuraldeep: endpoint to sign in against; opencode: gateway written into the row]:url:' \
                            '--home[override CODDY_HOME]:dir:_files -/'
                    else
                        _values 'subcommand' list login logout
                    fi
                    ;;
                rules)    _values 'subcommand' list ;;
                docs)
                    # The verb and the words after it, the flags and their
                    # values aside: --lang may stand anywhere, before the verb too.
                    local verb="" npos=0 i
                    for (( i = 2; i < CURRENT; i++ )); do
                        case $words[i] in
                            --lang|--limit) (( i++ )) ;;
                            --lang=*|--limit=*) ;;
                            *) if [[ -z $verb ]]; then verb=$words[i]; else (( npos++ )); fi ;;
                        esac
                    done
                    if [[ $words[CURRENT-1] == --lang ]]; then
                        _values 'language' en ru
                    elif [[ -z $verb ]]; then
                        compadd -- list search show --lang
                    elif [[ $verb == show ]] && (( npos == 0 )); then
                        # The pages the binary carries, from the binary itself.
                        _values 'page' ${(f)"$(coddy docs list --slugs 2>/dev/null)"}
                    elif [[ $verb == search ]]; then
                        compadd -- --limit --lang
                    else
                        compadd -- --lang
                    fi
                    ;;
                help)
                    # `coddy help <command>` names a command of its own.
                    _describe -t commands 'coddy command' commands
                    ;;
                update)
                    _arguments \
                        '--check[report whether a newer release exists]' \
                        '(-y --yes)'{-y,--yes}'[install without confirmation]' \
                        '--version[install a specific release tag]:tag:' \
                        '--repo[GitHub repository to take releases from]:repo:' \
                        '--no-notes[do not report what changed after the install]'
                    ;;
                cli|acp)
                    _arguments \
                        '--workspace-group[use the saved group for new local sessions]' \
                        '(-t --test-config)'{-t,--test-config}'[check config.yaml against the schema and exit]' \
                        '--dry-run[check config.yaml, then probe the paths, servers and credentials it names, and exit]' \
                        '--config[path to config.yaml]:file:_files' \
                        '--home[agent state directory]:directory:_files -/' \
                        '--cwd[default session working directory]:directory:_files -/' \
                        '--log-level[level, or a spec such as info,gateway.telegram=debug]:level:(debug info warn error)' \
                        '--remote[drive a remote coddy serve server]:remote:' \
                        '--remote-token[bearer token for --remote]:token:'
                    ;;
                desktop)
                    _arguments \
                        '--window[window backend]:backend:(auto browser native)' \
                        '--browser[browser to open the window with]:browser:_files' \
                        '--frame[keep a separate system title bar (macOS always keeps its buttons)]' \
                        '--auth[ask for the credential the configuration carries]' \
                        '--new-chat[open a new chat in --cwd, asking a desktop already running]' \
                        '--install-shortcut[install or repair the application menu shortcut and exit (Linux and Windows)]' \
                        '(-t --test-config)'{-t,--test-config}'[check config.yaml against the schema and exit]' \
                        '--config[path to config.yaml]:file:_files' \
                        '--home[agent state directory]:directory:_files -/' \
                        '--cwd[default workspace for new chats]:directory:_files -/' \
                        '--log-level[level, or a spec such as info,gateway.telegram=debug]:level:(debug info warn error)'
                    ;;
                serve)
                    _arguments \
                        '1: :((install\:"run coddy serve as a Windows service or systemd user service" uninstall\:"stop and remove the Windows service or systemd user service" status\:"report the background dispatcher" stop\:"stop the background dispatcher" restart\:"restart the background dispatcher" set-password\:"write the web UI sign-in account into config.yaml"))' \
                        '--user[account name for the web UI sign-in form (set-password)]:user:' \
                        '(-d --daemon)'{-d,--daemon}'[run in the background under a dispatcher]' \
                        '--hide-terminal[start the dispatcher without a terminal window]' \
                        '(-t --test-config)'{-t,--test-config}'[check config.yaml against the schema and exit]' \
                        '--dry-run[check config.yaml, then probe the paths, servers and credentials it names, and exit]' \
                        '--config[path to config.yaml]:file:_files' \
                        '--home[agent state directory]:directory:_files -/' \
                        '--cwd[default session working directory]:directory:_files -/' \
                        '--sessions-dir[sessions root]:directory:_files -/' \
                        '*--add-extension[install and enable this extension package at startup (repeatable)]:package:_files' \
                        '--log-level[level, or a spec such as info,gateway.telegram=debug]:level:(debug info warn error)' \
                        '-H[bind address for the HTTP API]:host:' \
                        '-P[listen port for the HTTP API]:port:' \
                        '--auth-token[bearer token for the HTTP API]:token:' \
                        '--http[run the HTTP API]' \
                        '--gateway[run the messenger gateway]' \
                        '--swarm[run the swarm relay]' \
                        '--scheduler[run the cron scheduler]' \
                        '--swarm-host[bind address for the relay]:host:' \
                        '--swarm-port[listen port for the relay]:port:' \
                        '--swarm-auth-token[bearer token clients present to the relay]:token:' \
                        '--swarm-pairing-token[credential nodes present to register]:token:' \
                        '--swarm-allow-insecure[bind the relay off loopback without a token]'
                    ;;
            esac
            ;;
    esac
}

_coddy "$@"
