# bash completion for coddy
#
# Keep the command list in sync with printUsage() in cmd/coddy/main.go.

_coddy() {
    local cur prev commands candidate
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    commands="cli acp serve desktop sessions workspace skills product plugin extensions mcp providers rules agents hooks docs update help"
    # The one-shot flags of the console, after `coddy` and after `coddy cli`.
    local prompt_flags="-p --prompt -i --prompt-file --no-stdin --ephemeral --workspace-group"

    # -i reads the prompt from a file (or - for stdin); --add-extension takes
    # the path of an extension package.
    case "${prev}" in
        -i|--prompt-file)
            COMPREPLY=($(compgen -f -- "${cur}"))
            return
            ;;
        -p|--project)
            if [ "${COMP_WORDS[1]}" = sessions ] && [ "${COMP_WORDS[2]}" = import ]; then
                COMPREPLY=()
                while IFS= read -r candidate; do COMPREPLY+=("${candidate}"); done < <(compgen -d -- "${cur}")
                return
            fi
            ;;
        --add-extension)
            COMPREPLY=($(compgen -f -- "${cur}"))
            return
            ;;
        --format)
            if [ "${COMP_WORDS[1]}" = sessions ] && [ "${COMP_WORDS[2]}" = export ]; then
                COMPREPLY=($(compgen -W "md html json jsonl zip" -- "${cur}"))
            else
                COMPREPLY=($(compgen -W "text json" -- "${cur}"))
            fi
            return
            ;;
        --origin)
            COMPREPLY=($(compgen -W "local gateway print" -- "${cur}"))
            return
            ;;
    esac

    if [ "${COMP_CWORD}" -eq 1 ]; then
        COMPREPLY=($(compgen -W "${commands} -h --help -v --version -c --continue ${prompt_flags} --resume" -- "${cur}"))
        return
    fi

    case "${COMP_WORDS[1]}" in
        workspace)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "set show forget" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && COMPREPLY=($(compgen -W "--cwd --home --file" -- "${cur}"))
            ;;
        sessions)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list show update delete export import" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = list ] && COMPREPLY=($(compgen -W "--cwd --origin --sessions-dir --format" -- "${cur}"))
            if [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = import ]; then
                if [[ "${cur}" = -* ]]; then
                    COMPREPLY=($(compgen -W "-p --project --sessions-dir" -- "${cur}"))
                else
                    COMPREPLY=()
                    while IFS= read -r candidate; do COMPREPLY+=("${candidate}"); done < <(compgen -f -- "${cur}")
                fi
            fi
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = export ] && COMPREPLY=($(compgen -W "--format --out --no-tools --no-thinking --sessions-dir" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = show ] && COMPREPLY=($(compgen -W "--sessions-dir --format" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = update ] && COMPREPLY=($(compgen -W "--sessions-dir --format --title --tags --archived" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = delete ] && COMPREPLY=($(compgen -W "--sessions-dir --format --yes" -- "${cur}"))
            ;;
        skills)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list enable disable add sync remove" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && [ "${COMP_WORDS[2]}" = add ] && COMPREPLY=($(compgen -W "--project" -- "${cur}"))
            ;;
        product)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "install run rollback export import" -- "${cur}"))
            ;;
        extensions)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list validate install enable disable remove view" -- "${cur}"))
            ;;
        plugin)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "marketplace install update remove enable disable list" -- "${cur}"))
            [ "${COMP_CWORD}" -eq 3 ] && [ "${prev}" = marketplace ] &&
                COMPREPLY=($(compgen -W "add list update remove trust untrust" -- "${cur}"))
            ;;
        mcp)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list trust untrust oauth" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && COMPREPLY=($(compgen -W "--cwd" -- "${cur}"))
            ;;
        providers)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list login logout" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && COMPREPLY=($(compgen -W "--type --browser --device --devin-cli --no-config --api-key --api-base --home" -- "${cur}"))
            ;;
        rules)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && COMPREPLY=($(compgen -W "--cwd" -- "${cur}"))
            ;;
        agents|hooks)
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "list trust untrust" -- "${cur}"))
            [ "${COMP_CWORD}" -gt 2 ] && COMPREPLY=($(compgen -W "--cwd" -- "${cur}"))
            ;;
        docs)
            # The verb and the words after it, the flags and their values
            # aside: --lang may stand anywhere, before the verb too. Bash
            # splits --lang=ru into --lang, = and ru, so a value after = is
            # skipped as well.
            local verb="" npos=0 i
            for ((i = 2; i < COMP_CWORD; i++)); do
                case "${COMP_WORDS[i]}" in
                    --lang|--limit)
                        ((i++))
                        [ "${COMP_WORDS[i]}" = "=" ] && ((i++))
                        ;;
                    --lang=*|--limit=*) ;;
                    *) if [ -z "${verb}" ]; then verb="${COMP_WORDS[i]}"; else ((npos++)); fi ;;
                esac
            done
            if [ "${prev}" = "--lang" ] || { [ "${prev}" = "=" ] && [ "${COMP_WORDS[COMP_CWORD-2]}" = "--lang" ]; }; then
                COMPREPLY=($(compgen -W "en ru" -- "${cur}"))
            elif [[ "${cur}" == --lang=* ]]; then
                COMPREPLY=($(compgen -P "--lang=" -W "en ru" -- "${cur#--lang=}"))
            elif [ -z "${verb}" ]; then
                COMPREPLY=($(compgen -W "list search show --lang" -- "${cur}"))
            elif [ "${verb}" = show ] && [ "${npos}" -eq 0 ]; then
                # The pages the binary carries, from the binary itself.
                COMPREPLY=($(compgen -W "$(coddy docs list --slugs 2>/dev/null)" -- "${cur}"))
            elif [ "${verb}" = search ]; then
                COMPREPLY=($(compgen -W "--limit --lang" -- "${cur}"))
            else
                COMPREPLY=($(compgen -W "--lang" -- "${cur}"))
            fi
            ;;
        update)
            COMPREPLY=($(compgen -W "--check -y --yes --version --repo --no-notes" -- "${cur}"))
            ;;
        help)
            # `coddy help <command>` names a command of its own.
            [ "${COMP_CWORD}" -eq 2 ] && COMPREPLY=($(compgen -W "${commands}" -- "${cur}"))
            ;;
        cli)
            COMPREPLY=($(compgen -W "-t --test-config --dry-run --config --home --cwd --log-level --log-output --log-file --log-format --remote --remote-token -c --continue ${prompt_flags} --model --mode --permission-mode" -- "${cur}"))
            ;;
        acp)
            COMPREPLY=($(compgen -W "-t --test-config --dry-run --config --home --cwd --log-level --log-output --log-file --log-format --remote --remote-token --workspace-group" -- "${cur}"))
            ;;
        -*)
            # `coddy -p ...`: the console's flags.
            COMPREPLY=($(compgen -W "-c --continue ${prompt_flags} --model --mode --permission-mode --session-id --cwd --remote --remote-token" -- "${cur}"))
            ;;
        desktop)
            COMPREPLY=($(compgen -W "--window --browser --frame --auth --new-chat --install-shortcut -t --test-config --config --home --cwd --log-level" -- "${cur}"))
            ;;
        serve)
            COMPREPLY=($(compgen -W "install uninstall status stop restart set-password --user -d --daemon --hide-terminal -t --test-config --dry-run --config --home --cwd --sessions-dir --session-id --add-extension --log-level --log-output --log-file --log-format -H --host -P --port --auth-token --http --gateway --swarm --scheduler --swarm-host --swarm-port --swarm-auth-token --swarm-pairing-token --swarm-allow-insecure" -- "${cur}"))
            ;;
    esac
}

complete -F _coddy coddy
