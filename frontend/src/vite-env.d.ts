/// <reference types="vite/client" />

declare module 'virtual:vscode-file-icons' {
    import type {IconifyJSON} from '@iconify/react'
    const collection: IconifyJSON
    export default collection
}
