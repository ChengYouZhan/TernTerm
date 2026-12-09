// The sudo password flow shared by "Open with sudo" and "save with sudo".
//
// run is tried first with the password already known for this editor ("" at
// first: works with NOPASSWD or a cached login). When the server says a
// password is needed or was wrong, ask() shows the password dialog (with
// the reason) and run is retried; ask() resolving null means cancelled.

export const needsPassword = (e: unknown) => /sudo: password required/.test(String(e))
export const wrongPassword = (e: unknown) => /sudo: wrong password/.test(String(e))
export const permissionDenied = (e: unknown) => /^(Error: )?permission denied/i.test(String(e))

export type Ask = (reason: 'required' | 'wrong') => Promise<string | null>

export async function withSudo<T>(known: string, run: (pw: string) => Promise<T>, ask: Ask):
    Promise<{ value: T, password: string } | null> {
    let pw = known
    for (;;) {
        try {
            return {value: await run(pw), password: pw}
        } catch (e) {
            const wrong = wrongPassword(e)
            if (!wrong && !needsPassword(e)) throw e
            const next = await ask(wrong ? 'wrong' : 'required')
            if (next === null) return null
            pw = next
        }
    }
}
