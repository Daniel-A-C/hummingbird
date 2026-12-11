#!/usr/bin/env bash
# hummingbird shell integration
#
# The hummingbird binary is a separate process, so it can never change the
# directory of the shell that launched it. Instead the binary prints the path it
# exited on, and this wrapper function does the actual `cd` inside your shell.
#
# Source this file from ~/.zshrc (or ~/.bashrc):
#     source /path/to/hummingbird/hummingbird.sh
#
# Usage:
#     hummingbird          # start browsing in the current directory
#     hummingbird ~/code   # start browsing in another directory
#     h                    # short alias

hummingbird() {
    # `command` skips this function and runs the real binary from $PATH.
    local hb_bin
    hb_bin="$(command -v hummingbird 2>/dev/null)"
    if [ -z "$hb_bin" ]; then
        echo "hummingbird: binary not found on \$PATH. Run 'make install' again." >&2
        return 127
    fi

    # Optional starting directory.
    if [ -n "$1" ]; then
        if [ -d "$1" ]; then
            cd "$1" || return 1
        else
            echo "hummingbird: '$1' is not a directory" >&2
            return 1
        fi
    fi

    # NOTE: do not name locals 'status' - it is a read-only special variable in zsh.
    local hb_selection hb_status
    hb_selection="$(command hummingbird)"
    hb_status=$?
    if [ "$hb_status" -ne 0 ]; then
        echo "hummingbird: exited with status $hb_status" >&2
        return "$hb_status"
    fi

    if [ -z "$hb_selection" ] || [ "$hb_selection" = "x" ] \
        || [ "$hb_selection" = "error_getting_wd_at_exit" ]; then
        # Nothing selected (quit with q / Esc / Ctrl-C) - stay put.
        :
    elif [ -d "$hb_selection" ]; then
        # A directory was returned: move the shell there.
        cd "$hb_selection" || return 1
    else
        # Check for "path:line" returned by content grep, or a plain file path.
        local target_file="$hb_selection"
        local target_line=""
        if [[ "$hb_selection" =~ ^(.+):([0-9]+)$ ]] && [ -f "${BASH_REMATCH[1]:-${match[1]:-}}" ]; then
            target_file="${BASH_REMATCH[1]:-${match[1]:-}}"
            target_line="${BASH_REMATCH[2]:-${match[2]:-}}"
        fi

        if [ -f "$target_file" ]; then
            # A file was selected: move to its directory, then maybe open it.
            local dir_of_file filename
            dir_of_file="$(dirname "$target_file")"
            filename="$(basename "$target_file")"

            if [ -d "$dir_of_file" ]; then
                cd "$dir_of_file" || return 1
            else
                echo "hummingbird: could not determine directory for '$target_file'." >&2
            fi

            if [ -x "$filename" ] && [ -z "$target_line" ]; then
                # Executable files are not opened in an editor, we only cd to them.
                :
            else
                local editor="${HUMMINGBIRD_EDITOR:-${EDITOR:-}}"
                if [ -z "$editor" ]; then
                    if command -v nvim >/dev/null 2>&1; then
                        editor="nvim"
                    elif command -v vim >/dev/null 2>&1; then
                        editor="vim"
                    fi
                fi
                if [ -n "$editor" ]; then
                    if [ -n "$target_line" ]; then
                        "$editor" "+$target_line" "$filename"
                    else
                        "$editor" "$filename"
                    fi
                else
                    echo "hummingbird: no editor found (set \$EDITOR)." >&2
                fi
            fi
        else
            echo "hummingbird returned: '$hb_selection'. Not a recognized file or directory." >&2
        fi
    fi

    if command -v lc >/dev/null 2>&1; then
        lc
    else
        clear
        ls -hl
    fi
}

alias h="hummingbird"
alias H="hummingbird"
