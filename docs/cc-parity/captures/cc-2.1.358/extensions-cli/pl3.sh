. fix.sh; mkfix
r plugin marketplace add ./mk --json
r plugin marketplace add ./mk --json
r plugin marketplace add ./nope --json
r plugin install gamma@localmk --json
r plugin list
r plugin install alpha@localmk --json
r plugin install nope@localmk --json
r plugin install broken@localmk --json
r plugin update alpha@localmk
r plugin update alpha@localmk --json
r plugin update alpha -s project
r plugin update alpha -s bogus
r plugin update gamma@nomk
r plugin disable gamma@localmk --json
r plugin disable gamma@localmk
r plugin disable alpha@localmk -s project
r plugin disable alpha@localmk -s local
r plugin disable alpha@localmk -s bogus
r plugin enable alpha@localmk -s project
r plugin enable gamma --json
r plugin enable alpha@localmk --json
r plugin disable alpha --json
r plugin disable -a --json
r plugin disable -a
r plugin enable gamma
r plugin list
r plugin uninstall alpha --json
r plugin uninstall gamma -s project
r plugin uninstall gamma -s bogus
r plugin uninstall gamma@localmk --json
r plugin prune --dry-run
r plugin prune -y
r plugin list
r plugin details gamma
r plugin install beta@localmk
r plugin details beta
r plugin details beta@localmk --json
r plugin marketplace update --json
r plugin marketplace update localmk --json
r plugin marketplace remove localmk --json
r plugin marketplace remove localmk --json
r plugin
r plugin bogus
r plugin install
r plugin uninstall
r plugin enable
r plugin disable
r plugin update
r plugin details
r plugin marketplace
r plugin marketplace add
r plugin marketplace remove
r plugin install --help
r plugin uninstall --help
r plugin enable --help
r plugin disable --help
r plugin update --help
r plugin list --help
r plugin details --help
r plugin validate --help
r plugin marketplace add --help
r plugin marketplace remove --help
r plugin marketplace update --help
r plugin marketplace list --help
r plugin prune --help
r plugin tag --help
r plugin init --help
