# `$$(` in a shell command (D354-78, OWN-112, 2026-12-22)

Made as in [../edit-write-rules](../edit-write-rules/NOTES.md). `dd1`: no
rules; `dd2`: `Bash(echo *)` and `Bash(grep *)` allowed. In single quotes or
with backslashes `$$(` is text and runs; in double quotes and unquoted it
asks, since shells differ.
