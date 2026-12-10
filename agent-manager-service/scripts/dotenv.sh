# shellcheck shell=bash
# load_dotenv FILE [override] exports the KEY=VALUE lines of FILE, as a
# dotenv loader does: a variable already set in the environment keeps its
# value, a later line wins over an earlier one, one pair of surrounding
# quotes is removed, and values are taken literally, never run as shell.
# With "override", FILE's values replace the environment's instead, for a
# runner whose file must decide what it touches.
load_dotenv() {
    local line key value loaded=" " override="${2:-}"
    while IFS= read -r line || [ -n "$line" ]; do
        line="${line%$'\r'}"
        line="${line#"${line%%[![:space:]]*}"}"
        case "$line" in '' | '#'*) continue ;; esac
        line="${line#export }"
        case "$line" in *=*) ;; *) continue ;; esac
        key="${line%%=*}"
        key="${key%"${key##*[![:space:]]}"}"
        value="${line#*=}"
        value="${value#"${value%%[![:space:]]*}"}"
        value="${value%"${value##*[![:space:]]}"}"
        [[ "$key" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || continue
        case "$value" in
        \"*\") [ "${#value}" -ge 2 ] && value="${value:1:${#value}-2}" ;;
        \'*\') [ "${#value}" -ge 2 ] && value="${value:1:${#value}-2}" ;;
        esac
        case "$loaded" in
        *" $key "*) ;;
        *)
            [ "$override" != override ] && [ -n "${!key+x}" ] && continue
            loaded="$loaded$key "
            ;;
        esac
        export "$key=$value"
    done <"$1"
}
