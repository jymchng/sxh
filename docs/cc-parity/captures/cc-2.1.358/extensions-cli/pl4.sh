. fix.sh; mkfix
r plugin marketplace add ./mk --json
r plugin install gamma@localmk
r plugin list --json
r plugin uninstall nope --json
r plugin update nope --json
r plugin update alpha -s project --json
r plugin install alpha -s bogus --json
r plugin install missing@localmk --json
r plugin install alpha@nomk --json
r plugin install zzz --json
r plugin install zzz
r plugin enable nope --json
r plugin enable alpha -s user
r plugin enable alpha -s project
r plugin disable gamma -s project
r plugin disable gamma -s project
r plugin disable gamma -s project --json
r plugin enable gamma -s project --json
r plugin install beta@localmk -s project --json
r plugin uninstall beta@localmk --json
r plugin uninstall beta@localmk -s local --json
r plugin uninstall beta -s project --keep-data --json
r plugin disable -a --json
r plugin disable -a --json
r plugin marketplace update nomk --json
r plugin marketplace remove
r plugin marketplace list --json
r plugin uninstall alpha
r plugin install gamma@localmk -s project
r plugin install gamma@localmk --json
r plugin uninstall gamma
r plugin list
r plugin prune --dry-run
r plugin prune
r plugin prune -y
r plugin list
f $CFG/settings.json
f $W/$D/settings.json
f $CFG/plugins/installed_plugins.json
