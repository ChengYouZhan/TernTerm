// Save-then-connect for the SSH dialog.
//
// The profile is saved before connecting, so a typo'd password, an
// unreachable host or a cancelled host-key prompt never loses what the
// user typed: the session is already in the sidebar to edit and retry.
//
// A failed save must not block the connection (e.g. the keychain refused
// the password): it is reported as saveError instead. When the connection
// fails too, both errors end up in the thrown message.

export async function saveThenConnect<R>(
    save: (() => Promise<void>) | null,
    connect: () => Promise<R>,
): Promise<{ result: R, saveError: string }> {
    let saveError = ''
    if (save) {
        try {
            await save()
        } catch (e) {
            saveError = String(e)
        }
    }
    try {
        return {result: await connect(), saveError}
    } catch (e) {
        if (!saveError) throw e
        throw new Error(`${String(e)} (saving the session also failed: ${saveError})`)
    }
}
