. fix.sh; mkfix
r plugin --help
r plugin list
r plugin list --json
r plugin marketplace --help
r plugin marketplace list
r plugin marketplace list --json
r plugin marketplace add ./mk
r plugin marketplace add ./mk
r plugin marketplace add ./nope
r plugin marketplace list
r plugin marketplace list --json
r plugin list --available --json
r plugin install alpha
r plugin install alpha@localmk
r plugin install alpha@localmk
r plugin install nope@localmk
r plugin install alpha@nomk
r plugin install beta@localmk -s project
r plugin install broken@localmk
r plugin install missing@localmk
r plugin install gamma@localmk -s local
r plugin install alpha@localmk -s bogus
r plugin list
r plugin list --json
r plugin disable alpha
r plugin disable alpha
r plugin list
r plugin enable alpha@localmk
r plugin enable alpha@localmk
r plugin enable nope
r plugin disable nope
r plugin disable --all
r plugin list
r plugin enable beta@localmk -s project
r plugin update alpha
r plugin update nope
r plugin details alpha
r plugin details alpha@localmk
r plugin details nope
r plugin uninstall beta@localmk
r plugin uninstall beta@localmk -s project
r plugin uninstall alpha
r plugin uninstall alpha
r plugin uninstall nope
r plugin list
r plugin marketplace update
r plugin marketplace update localmk
r plugin marketplace update nomk
r plugin marketplace remove nomk
r plugin marketplace remove localmk
r plugin marketplace list
r plugin list
f $CFG/settings.json
f $W/$D/settings.json
f $W/$D/settings.local.json
f $CFG/plugins/installed_plugins.json
f $CFG/plugins/known_marketplaces.json
(cd $CFG/plugins && find . | sort | head -60)
