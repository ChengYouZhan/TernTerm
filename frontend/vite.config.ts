import {readFileSync} from 'node:fs'
import {resolve} from 'node:path'
import {defineConfig, Plugin} from 'vite'
import react from '@vitejs/plugin-react'

// Bundles only the subset of @iconify-json/vscode-icons referenced by
// src/fileIcons.json and the handful of Lucide UI icons we use, so icons work
// 100% offline with a tiny bundle.
function subsetIcons(): Plugin {
  const fileVirtualId = 'virtual:vscode-file-icons'
  const fileResolvedId = '\0' + fileVirtualId
  const uiVirtualId = 'virtual:ui-icons'
  const uiResolvedId = '\0' + uiVirtualId
  return {
    name: 'subset-iconify-icons',
    resolveId(id) {
      if (id === fileVirtualId) return fileResolvedId
      if (id === uiVirtualId) return uiResolvedId
    },
    load(id) {
      if (id === fileResolvedId) {
        const mapPath = resolve(__dirname, 'src/fileIcons.json')
        const map = JSON.parse(readFileSync(mapPath, 'utf8'))
        const wanted = new Set<string>([
          map.defaultFolder,
          map.defaultFile,
          ...Object.values<string>(map.names),
          ...Object.values<string>(map.extensions),
        ])
        const fullPath = resolve(__dirname, 'node_modules/@iconify-json/vscode-icons/icons.json')
        const full = JSON.parse(readFileSync(fullPath, 'utf8'))
        const icons: Record<string, unknown> = {}
        for (const name of wanted) {
          if (full.icons[name]) icons[name] = full.icons[name]
        }
        return `export default ${JSON.stringify({prefix: full.prefix, width: full.width, height: full.height, icons})}`
      }
      if (id === uiResolvedId) {
        const fullPath = resolve(__dirname, 'node_modules/@iconify-json/lucide/icons.json')
        const full = JSON.parse(readFileSync(fullPath, 'utf8'))
        const wanted = ['house', 'server', 'usb', 'smartphone', 'arrow-left-right', 'zap', 'activity', 'puzzle', 'panel-right', 'panel-left']
        const icons: Record<string, unknown> = {}
        for (const name of wanted) {
          if (full.icons[name]) icons[name] = full.icons[name]
        }
        return `export default ${JSON.stringify({prefix: full.prefix, width: full.width, height: full.height, icons})}`
      }
    },
  }
}

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [react(), subsetIcons()]
})
