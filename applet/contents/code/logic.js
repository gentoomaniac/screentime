.pragma library

// Pure functions of the applet: the status JSON to a view model, formatting, and the command lines.
// They know nothing of QML, so qmltestrunner can test them (applet/tests).

const MINUTES_PER_DAY = 24 * 60
const ATTENTION_MINUTES = 10
const SPANS = ["15", "30", "60", "120", "180", "day"]
const MAX_NOTE_CHARACTERS = 200

const UNKNOWN = { state: "unknown" }

function isNumber(value) {
    return typeof value === "number" && isFinite(value)
}

function toDate(text) {
    const date = new Date(text)
    return isNaN(date.getTime()) ? null : date
}

// Monday first, as the week view shows it: 0 is Monday.
function mondayIndex(date) {
    return (date.getDay() + 6) % 7
}

// The weekday of an "YYYY-MM-DD" day as Go numbers it (0 is Sunday), or null.
function goWeekday(isoDay) {
    const parts = /^(\d{4})-(\d{2})-(\d{2})$/.exec(isoDay || "")
    if (!parts) {
        return null
    }
    return new Date(Date.UTC(+parts[1], +parts[2] - 1, +parts[3])).getUTCDay()
}

function windows(list, kind) {
    return (Array.isArray(list) ? list : [])
        .filter(w => w && isNumber(w.start) && isNumber(w.end) && w.end > w.start)
        .map(w => ({
            start: Math.max(0, w.start),
            end: Math.min(MINUTES_PER_DAY, w.end),
            kind: kind
        }))
}

// Seven columns, Monday first. A day without allowed windows is open all day: one allowed block
// over the whole axis, with the denied windows drawn on top of it.
function weekBlocks(rules, now) {
    if (!rules || !Array.isArray(rules.days) || rules.days.length !== 7) {
        return []
    }
    const today = mondayIndex(now)
    const week = []
    for (let column = 0; column < 7; column++) {
        const goDay = (column + 1) % 7
        const day = rules.days[goDay] || {}
        const allowed = windows(day.allowed, "allowed")
        const openAllDay = allowed.length === 0
        week.push({
            goWeekday: goDay,
            budgetMinutes: isNumber(day.budget_minutes) ? day.budget_minutes : 0,
            openAllDay: openAllDay,
            isToday: column === today,
            blocks: (openAllDay ? [{ start: 0, end: MINUTES_PER_DAY, kind: "allowed" }] : allowed)
                .concat(windows(day.denied, "denied"))
        })
    }
    return week
}

function parseRequest(request) {
    if (!request || typeof request.state !== "string") {
        return null
    }
    return {
        spanMinutes: isNumber(request.span_minutes) ? request.span_minutes : 0,
        note: typeof request.note === "string" ? request.note : "",
        state: request.state
    }
}

function parseAnswer(answer) {
    if (!answer || typeof answer.state !== "string") {
        return null
    }
    return {
        state: answer.state,
        spanMinutes: isNumber(answer.span_minutes) ? answer.span_minutes : 0
    }
}

// The view model for the output of `screentime-client status --json`. Anything that is not that
// output (a failed command, empty or broken JSON, missing numbers) is the unknown state.
function parseStatus(text, now) {
    let status
    try {
        status = JSON.parse(text)
    } catch (e) {
        return UNKNOWN
    }
    if (!status || typeof status.managed !== "boolean") {
        return UNKNOWN
    }
    if (!status.managed) {
        return { state: "unmanaged" }
    }
    if (!isNumber(status.minutes_left) || !isNumber(status.used_minutes)
            || typeof status.allowed !== "boolean") {
        return UNKNOWN
    }

    const week = weekBlocks(status.rules, now)
    const budgetWeekday = goWeekday(status.budget_day)
    const budgetDay = week.find(day => day.goWeekday === budgetWeekday)
        || week.find(day => day.isToday)
    const budgetMinutes = budgetDay ? budgetDay.budgetMinutes : 0
    const grantUntil = status.grant ? toDate(status.grant.until) : null

    return {
        state: "managed",
        allowed: status.allowed,
        reason: status.reason || "",
        minutesLeft: status.minutes_left,
        usedMinutes: status.used_minutes,
        budgetMinutes: budgetMinutes,
        ringFraction: ringFraction(status.minutes_left, status.used_minutes, budgetMinutes),
        level: level(status.minutes_left),
        nextChange: toDate(status.next_change),
        grant: grantUntil ? { until: grantUntil, counts: status.grant.counts !== false } : null,
        week: week,
        request: parseRequest(status.request),
        answer: parseAnswer(status.answer)
    }
}

// The share of the day's budget that is left. Extra minutes the parent added raise what was used
// plus what is left above the plain budget, so they are in the denominator.
function ringFraction(minutesLeft, usedMinutes, budgetMinutes) {
    const total = Math.max(budgetMinutes, usedMinutes + minutesLeft)
    if (total <= 0) {
        return 0
    }
    return Math.min(1, Math.max(0, minutesLeft / total))
}

function level(minutesLeft) {
    if (minutesLeft <= 0) {
        return "out"
    }
    return minutesLeft < ATTENTION_MINUTES ? "attention" : "ok"
}

function pad2(number) {
    return number < 10 ? "0" + number : String(number)
}

// "1:23" from an hour on, plain minutes under it.
function formatLeft(minutes) {
    const whole = Math.max(0, Math.floor(minutes))
    return whole < 60 ? String(whole) : Math.floor(whole / 60) + ":" + pad2(whole % 60)
}

// "1 h 23 min", "2 h", "45 min".
function formatDuration(minutes) {
    const whole = Math.max(0, Math.floor(minutes))
    const hours = Math.floor(whole / 60)
    const rest = whole % 60
    if (hours === 0) {
        return rest + " min"
    }
    return rest === 0 ? hours + " h" : hours + " h " + rest + " min"
}

// A string for `sh -c`: the Plasma5Support executable engine takes one command line and runs it
// through the shell, so what the child types has to be quoted, not passed as a list.
function shellQuote(text) {
    return "'" + String(text).replace(/'/g, "'\\''") + "'"
}

function statusCommand(clientPath) {
    return shellQuote(clientPath) + " status --json"
}

// The note goes in as --note=<quoted>, so a note that starts with "-" is no option.
function requestCommand(clientPath, span, note) {
    if (SPANS.indexOf(span) < 0) {
        throw new Error("unknown span " + span)
    }
    const trimmed = String(note).trim()
    let command = shellQuote(clientPath) + " request " + span
    if (trimmed !== "") {
        command += " --note=" + shellQuote(trimmed)
    }
    return command
}

// Characters as the client counts them (code points), not UTF-16 units. Array.from(string) does
// not split by code point in QML's JavaScript engine, a for...of loop does.
function codePoints(text) {
    const characters = []
    for (const character of text) {
        characters.push(character)
    }
    return characters
}

function noteLength(note) {
    return codePoints(note).length
}

function cutNote(note) {
    return codePoints(note).slice(0, MAX_NOTE_CHARACTERS).join("")
}

// What the request command's end means: sent, asked again too soon, or failed with a message.
function requestResult(exitCode, stderr) {
    if (exitCode === 0) {
        return { ok: true, tooSoon: false, message: "" }
    }
    const message = String(stderr || "").trim().split("\n").pop()
    return { ok: false, tooSoon: /too soon/.test(message), message: message }
}
