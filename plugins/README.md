# Bundled plugins

Every folder here is a Ternterm plugin. They are embedded in the executable
and listed under **Plugins** on the Home pane, switched off until you enable
them (enabling shows the permissions the plugin asks for).

| Folder | What it does |
| --- | --- |
| `llm-recorder/` | Records what you do in a terminal and has your local LLM turn it into a script. |
| `llm-assistant/` | Ask your local LLM about the terminal output (logs, errors) or how to use a command; it suggests questions you can click. |

Your own plugins go in `%APPDATA%\Ternterm\plugins\<id>\` (Linux:
`~/.config/Ternterm/plugins/<id>/`). How to write one: [docs/plugins.md](../docs/plugins.md).

During development, run the app with `TERNTERM_PLUGINS_DIR` set to this
folder so edits are picked up when you reload the plugin, without a rebuild.
