# Keeps root's commands over a restart, if the owner wants that (Settings, Console).
if [ -n "${BASH_VERSION:-}" ] && [ "$(id -u)" = 0 ] && [ -e /run/arknas/keep-commands ]; then
  HISTFILE=/etc/arknas/commands; HISTSIZE=2000; HISTFILESIZE=2000; HISTCONTROL=ignoreboth; shopt -s histappend
fi
