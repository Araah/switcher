# layout-switcher

[Русский](README.ru.md)

A small tray app for Windows that fixes text typed in the wrong keyboard layout. Type "ghbdtn", hit space, get "привет". Runs offline.

It asks the Windows spell checker first and falls back to letter pair statistics for Russian, English, Portuguese and Spanish. The statistics come from `internal/detect/corpus`: Chekhov "The Duel" (lib.ru), Jerome "Three Men in a Boat" and Quiroga "Cuentos de amor de locura y de muerte" (Project Gutenberg), Portuguese Wikipedia articles. When unsure it leaves the word alone. Tested on Chekhov's "Kashtanka" and the rest of Jerome (`internal/detect/testdata`): 87% fixed without the dictionary, no false fixes. Password fields are never touched.

Double Shift converts the last word or the selected text, or just switches the layout.

Build with `.\build.ps1` (needs Go in WSL). Put [upx.exe](https://github.com/upx/upx/releases) into `tools` to get a smaller exe.

Settings and log: `%APPDATA%\LayoutSwitcher`. Run `check.exe word` to see why a word was or wasn't fixed.
