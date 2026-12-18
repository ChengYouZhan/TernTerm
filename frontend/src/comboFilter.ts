// comboItems picks which options a ComboBox menu shows. A menu opened with
// the ▾ button or a click shows every option, even when the field already
// holds one of them: a native <datalist> filters by the current value, so a
// field set to "gpt-oss-20b" only ever offered that one model. Only after
// the user types does the menu narrow to options containing the text.
export function comboItems(options: string[], query: string, filtering: boolean): string[] {
    const q = query.trim().toLowerCase()
    if (!filtering || !q) return options
    return options.filter(o => o.toLowerCase().includes(q))
}
