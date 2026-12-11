// One file-panel API over the three backends. A panel is identified by its
// "fsId": the SSH terminal tab ID for SFTP, "adb:<serial>" for a device, or
// "local:<termID>" for a local shell. Transfers carry the same ID in sessionId.
import * as App from '../wailsjs/go/main/App'
import {sftpfs, textfile} from '../wailsjs/go/models'
import type {Transfer} from './Transfers'

export type Entry = {
    name: string
    path: string
    size: number
    mode: string
    modTime: number
    isDir: boolean
    isLink: boolean
}

export type TextFile = textfile.TextFile
export type BinaryFile = textfile.BinaryFile

export type FileAPI = {
    kind: 'sftp' | 'adb' | 'local'
    home(): Promise<string>
    // The machine's name, to check a terminal's folder report is about it.
    hostname(): Promise<string>
    list(dir: string): Promise<Entry[]>
    mkdir(p: string): Promise<void>
    rename(from: string, to: string): Promise<void>
    remove(p: string): Promise<void>
    upload(localPaths: string[], dir: string): Promise<string[]>
    uploadPick(dir: string): Promise<string[]>
    downloadPick(paths: string[]): Promise<string[]>
    transfers(): Promise<Transfer[]>
    cancel(id: string): Promise<void>
    clearFinished(): Promise<void>
    readText(p: string): Promise<TextFile>
    writeText(tf: TextFile, force: boolean): Promise<TextFile>
    readBinary(p: string): Promise<BinaryFile>
    // Only SFTP downloads to a temp file and syncs external edits back.
    editExternal?(p: string): Promise<sftpfs.ExternalEdit>
    // Local files open directly in their OS-associated app or file manager.
    openExternal?(p: string): Promise<void>
    reveal?(p: string): Promise<void>
    // As root through sudo (SSH only). password "" tries without one.
    readTextSudo?(p: string, password: string): Promise<TextFile>
    writeTextSudo?(tf: TextFile, force: boolean, password: string): Promise<TextFile>
}

const ADB = 'adb:'
const LOCAL = 'local:'

export function adbFsId(serial: string): string { return ADB + serial }
export function localFsId(termId: string): string { return LOCAL + termId }

export function apiFor(fsId: string): FileAPI {
    if (fsId.startsWith(LOCAL)) {
        return {
            kind: 'local',
            home: () => App.LocalHome(),
            hostname: () => App.LocalHostname(),
            list: async d => (await App.LocalList(d)) ?? [],
            mkdir: p => App.LocalMkdir(p),
            rename: (a, b) => App.LocalRename(a, b),
            remove: p => App.LocalRemove(p),
            upload: (l, d) => App.LocalUpload(fsId, l, d),
            uploadPick: d => App.LocalUploadPick(fsId, d),
            downloadPick: p => App.LocalDownloadPick(fsId, p),
            transfers: async () => ((await App.LocalTransfers()) ?? []) as unknown as Transfer[],
            cancel: App.LocalCancelTransfer,
            clearFinished: App.LocalClearFinished,
            readText: p => App.LocalReadText(p),
            writeText: (tf, f) => App.LocalWriteText(tf, f),
            readBinary: p => App.LocalReadBinary(p),
            openExternal: p => App.LocalOpenExternal(p),
            reveal: p => App.RevealPath(p),
        }
    }
    if (fsId.startsWith(ADB)) {
        const s = fsId.slice(ADB.length)
        return {
            kind: 'adb',
            home: () => App.ADBHome(s),
            hostname: () => App.ADBHostname(s),
            list: async d => (await App.ADBList(s, d)) ?? [],
            mkdir: p => App.ADBMkdir(s, p),
            rename: (a, b) => App.ADBRename(s, a, b),
            remove: p => App.ADBRemove(s, p),
            upload: (l, d) => App.ADBUpload(s, l, d),
            uploadPick: d => App.ADBUploadPick(s, d),
            downloadPick: p => App.ADBDownloadPick(s, p),
            transfers: async () => ((await App.ADBTransfers()) ?? []) as unknown as Transfer[],
            cancel: App.ADBCancelTransfer,
            clearFinished: App.ADBClearFinished,
            readText: p => App.ADBReadText(s, p),
            writeText: (tf, f) => App.ADBWriteText(s, tf, f),
            readBinary: p => App.ADBReadBinary(s, p),
        }
    }
    const s = fsId
    return {
        kind: 'sftp',
        home: () => App.SFTPHome(s),
        hostname: () => App.SFTPHostname(s),
        list: async d => (await App.SFTPList(s, d)) ?? [],
        mkdir: p => App.SFTPMkdir(s, p),
        rename: (a, b) => App.SFTPRename(s, a, b),
        remove: p => App.SFTPRemove(s, p),
        upload: (l, d) => App.SFTPUpload(s, l, d),
        uploadPick: d => App.SFTPUploadPick(s, d),
        downloadPick: p => App.SFTPDownloadPick(s, p),
        transfers: async () => ((await App.SFTPTransfers()) ?? []) as unknown as Transfer[],
        cancel: App.SFTPCancelTransfer,
        clearFinished: App.SFTPClearFinished,
        readText: p => App.SFTPReadText(s, p),
        writeText: (tf, f) => App.SFTPWriteText(s, tf, f),
        readBinary: p => App.SFTPReadBinary(s, p),
        editExternal: p => App.SFTPEditExternal(s, p),
        readTextSudo: (p, pw) => App.SFTPReadTextSudo(s, p, pw),
        writeTextSudo: (tf, f, pw) => App.SFTPWriteTextSudo(s, tf, f, pw),
    }
}
