package mcp

// AgentInstructions is returned in MCP initialize.result.instructions and via
// the ternterm://instructions resource so external Agents know how to operate
// Ternterm safely and effectively.
const AgentInstructions = `# Ternterm MCP Server — Agent Operating Guide

Ternterm is a cross-platform terminal toolbox managing Local Shells, SSH/SFTP hosts, Serial Console devices, and ADB Android devices. Every session you open and every command you send is displayed live in the user's Ternterm GUI.

## Recommended Workflow
1. **Discover first**: Call list_devices, list_ssh_profiles, and list_sessions before opening new connections. Reuse an existing session when appropriate.
2. **Open a session**: Use open_local_shell, connect_ssh (prefer saved profileId), open_serial, or open_adb_shell. The tab appears immediately in Ternterm's UI with an Agent badge.
3. **Send commands cleanly**:
   - Include a newline (\r or \n) when executing shell commands via send_input.
   - Use wait_for_output (with a prompt or expected marker) or read_output to inspect results instead of blind sleeping.
   - For binary serial protocols, use send_hex.
4. **Files & Monitoring**:
   - Use fs_list, fs_read_text, fs_write_text, fs_upload, fs_download to manage files on Local ("local:<sessionId>"), SSH ("<sessionId>"), or ADB ("adb:<serial>") targets.
   - Use sysmon_sample to inspect CPU/RAM/disk/temperature on local or SSH hosts.
   - Use script_list / script_run to trigger deterministic user scripts for repetitive loops.

## Safety & User Collaboration
- Ternterm enforces the user's selected security mode:
  - **semi-auto** (default): Normal operations run automatically; destructive or privileged commands (rm -rf, sudo, reboot, dd, mkfs, flash, system file edits, raw hex) pause for user confirmation.
  - **manual**: All state-changing actions require user confirmation.
  - **full-auto**: All actions run automatically unless the user activates the Kill Switch.
- **Handling user feedback**: If a tool returns a message starting with "User declined this action and provided alternative instructions:", STOP and follow the user's alternative instructions rather than retrying the blocked command.
- **Never** ask the user to expose passwords in plain text; connect_ssh automatically uses saved OS keychain/vault credentials when profileId is provided.
`
