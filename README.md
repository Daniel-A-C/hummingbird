A command line file manager

Hummingbird is a terminal file manager that leaves your shell in the directory
you navigated to, so you can use it to move around your terminal quickly.

## Install

Requires [Go](https://go.dev) (`brew install go` on macOS).

```sh
git clone https://github.com/Daniel-A-C/hummingbird.git
cd hummingbird
make install
source ~/.zshrc     # or ~/.bashrc
```

`make install` will:

1. Build the `hummingbird` binary.
2. Install it to `~/.local/bin` (override with `PREFIX=/usr/local make install`).
3. Add `~/.local/bin` to your `PATH` in your shell rc file.
4. Source `hummingbird.sh` from your shell rc file so the `hummingbird` shell
   function and the `h` alias are available.

## Usage

```sh
hummingbird          # browse from the current directory
hummingbird ~/code   # browse starting somewhere else
h                    # short alias
```

### Keys

| Key                    | Action                                          |
| ---------------------- | ----------------------------------------------- |
| `asdfghjkl;zxcvbnm,./` | Select the matching entry (see the hints column) |
| `e`                    | Go up to the parent directory                    |
| `y`                    | Toggle hidden files                              |
| `u`                    | Toggle key hints                                 |
| `?`                    | Settings menu                                    |
| `q` / `Esc` / `Ctrl+C` | Quit, staying in the current directory           |

Selecting a **directory** navigates into it. Selecting a **file** exits and
leaves your shell in that file's directory; non-executable files are opened in
your editor (`$HUMMINGBIRD_EDITOR`, then `$EDITOR`, then `nvim`/`vim`).
On exit the screen is cleared and `lc` (if installed) or `ls -hl` is run.

## How the directory change works

A child process can never change its parent shell's working directory. So the
binary prints the path it exited on to stdout, and the `hummingbird` shell
function in `hummingbird.sh` performs the actual `cd` inside your shell. This is
why the wrapper must be *sourced* from your rc file rather than executed.

