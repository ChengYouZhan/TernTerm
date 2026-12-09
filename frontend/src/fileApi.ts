// One file-panel API over the two backends. A panel is identified by its
// "fsId": the SSH terminal tab ID for SFTP, or "adb:<serial>" for a device.
// Transfers carry the same ID in their sessionId field.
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

export type FileAPI = {
    kind: 'sftp' | 'adb'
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
    // Only SFTP can open files in an external app and sync them back.
    editExternal?(p: string): Promise<sftpfs.ExternalEdit>
    // As root through sudo (SSH only). password "" tries without one.
    readTextSudo?(p: string, password: string): Promise<TextFile>
    writeTextSudo?(tf: TextFile, force: boolean, password: string): Promise<TextFile>
}

const ADB = 'adb:'

export function adbFsId(serial: string): string { return ADB + serial }

export function apiFor(fsId: string): FileAPI {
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
        editExternal: p => App.SFTPEditExternal(s, p),
        readTextSudo: (p, pw) => App.SFTPReadTextSudo(s, p, pw),
        writeTextSudo: (tf, f, pw) => App.SFTPWriteTextSudo(s, tf, f, pw),
    }
}
