import QtQuick
import QtTest
import "../contents/code/logic.js" as Logic

TestCase {
    name: "logic"

    // Wednesday 2026-12-30, 12:00 local time.
    readonly property var now: new Date(2026, 11, 30, 12, 0)

    function statusJson(changes) {
        const days = []
        for (let i = 0; i < 7; i++) {
            days.push({ budget_minutes: 60 + i * 10, allowed: [], denied: [] })
        }
        days[3] = { budget_minutes: 120, allowed: [{ start: 480, end: 1200 }], denied: [{ start: 720, end: 780 }] }
        const status = {
            managed: true, allowed: true, minutes_left: 83, used_minutes: 37,
            budget_day: "2026-12-30", next_change: "2026-12-30T20:00:00Z",
            rules: { reset_minute: 0, days: days }
        }
        return JSON.stringify(Object.assign(status, changes))
    }

    function test_managedViewModel() {
        const model = Logic.parseStatus(statusJson({
            grant: { until: "2026-12-30T16:30:00Z", counts: false },
            request: { span_minutes: 0, note: "homework", state: "pending" },
            answer: { state: "approved", span_minutes: 30 }
        }), now)
        compare(model.state, "managed")
        compare(model.minutesLeft, 83)
        compare(model.usedMinutes, 37)
        compare(model.budgetMinutes, 120)
        compare(model.level, "ok")
        compare(model.grant.counts, false)
        compare(model.grant.until.getTime(), Date.parse("2026-12-30T16:30:00Z"))
        compare(model.request.spanMinutes, 0)
        compare(model.request.note, "homework")
        compare(model.answer.state, "approved")
        compare(model.answer.spanMinutes, 30)
        compare(model.nextChange.getTime(), Date.parse("2026-12-30T20:00:00Z"))
    }

    function test_withoutGrantRequestOrAnswer() {
        const model = Logic.parseStatus(statusJson({}), now)
        compare(model.grant, null)
        compare(model.request, null)
        compare(model.answer, null)
    }

    function test_unmanaged() {
        compare(Logic.parseStatus('{"managed":false,"allowed":true,"minutes_left":0,"used_minutes":0}', now).state,
                "unmanaged")
    }

    function test_unknownOnBadInput_data() {
        return [
            { tag: "empty", text: "" },
            { tag: "not json", text: "screentime-client: error: no socket" },
            { tag: "truncated", text: '{"managed":true,"minu' },
            { tag: "null", text: "null" },
            { tag: "a number", text: "42" },
            { tag: "no managed", text: '{"allowed":true}' },
            { tag: "managed not boolean", text: '{"managed":"yes"}' },
            { tag: "minutes missing", text: '{"managed":true,"allowed":true,"used_minutes":0}' },
            { tag: "minutes a string", text: '{"managed":true,"allowed":true,"minutes_left":"5","used_minutes":0}' },
            { tag: "undefined", text: undefined }
        ]
    }

    function test_unknownOnBadInput(data) {
        compare(Logic.parseStatus(data.text, now).state, "unknown")
    }

    function test_weekIsMondayFirst() {
        const week = Logic.parseStatus(statusJson({}), now).week
        compare(week.length, 7)
        // Go's weekday 1 (Monday) has the budget 70 in the fixture, Sunday (0) comes last with 60.
        compare(week[0].goWeekday, 1)
        compare(week[0].budgetMinutes, 70)
        compare(week[6].goWeekday, 0)
        compare(week[6].budgetMinutes, 60)
        // 2026-12-30 is a Wednesday: the third column, which is Go's weekday 3.
        compare(week[2].isToday, true)
        compare(week.filter(day => day.isToday).length, 1)
        compare(week[2].budgetMinutes, 120)
    }

    function test_weekBlocks() {
        const week = Logic.parseStatus(statusJson({}), now).week
        compare(week[2].openAllDay, false)
        compare(week[2].blocks, [
            { start: 480, end: 1200, kind: "allowed" },
            { start: 720, end: 780, kind: "denied" }
        ])
        compare(week[0].openAllDay, true)
        compare(week[0].blocks, [{ start: 0, end: 1440, kind: "allowed" }])
    }

    function test_weekIgnoresBrokenWindows() {
        const text = statusJson({})
        const status = JSON.parse(text)
        status.rules.days[3].allowed = [{ start: 600, end: 600 }, { start: "x", end: 5 }, { start: -30, end: 2000 }]
        status.rules.days[3].denied = null
        compare(Logic.parseStatus(JSON.stringify(status), now).week[2].blocks,
                [{ start: 0, end: 1440, kind: "allowed" }])
    }

    function test_noWeekWithoutSevenDays() {
        compare(Logic.parseStatus(statusJson({ rules: { days: [] } }), now).week, [])
        compare(Logic.parseStatus(statusJson({ rules: undefined }), now).week, [])
    }

    function test_budgetIsOfTheBudgetDay() {
        // Before the reset the budget day is still Tuesday (Go weekday 2, budget 80).
        compare(Logic.parseStatus(statusJson({ budget_day: "2026-12-29" }), now).budgetMinutes, 80)
    }

    function test_formatLeft() {
        compare(Logic.formatLeft(83), "1:23")
        compare(Logic.formatLeft(60), "1:00")
        compare(Logic.formatLeft(65), "1:05")
        compare(Logic.formatLeft(45), "45")
        compare(Logic.formatLeft(0), "0")
        compare(Logic.formatLeft(-3), "0")
        compare(Logic.formatLeft(600), "10:00")
    }

    function test_formatDuration() {
        compare(Logic.formatDuration(83), "1 h 23 min")
        compare(Logic.formatDuration(120), "2 h")
        compare(Logic.formatDuration(45), "45 min")
        compare(Logic.formatDuration(0), "0 min")
    }

    function test_ringFraction() {
        compare(Logic.ringFraction(83, 37, 120), 83 / 120)
        compare(Logic.ringFraction(0, 120, 120), 0)
        compare(Logic.ringFraction(120, 0, 120), 1)
        // Extra minutes: 30 min added to a 120 min budget, 100 used, 50 left.
        compare(Logic.ringFraction(50, 100, 120), 50 / 150)
        compare(Logic.ringFraction(0, 0, 0), 0)
        compare(Logic.ringFraction(-5, 10, 0), 0)
    }

    function test_level() {
        compare(Logic.level(60), "ok")
        compare(Logic.level(10), "ok")
        compare(Logic.level(9), "attention")
        compare(Logic.level(1), "attention")
        compare(Logic.level(0), "out")
    }

    function test_shellQuote() {
        compare(Logic.shellQuote("plain"), "'plain'")
        compare(Logic.shellQuote("it's \"quoted\" $(x) `y`"), "'it'\\''s \"quoted\" $(x) `y`'")
    }

    function test_commands() {
        compare(Logic.statusCommand("/usr/bin/screentime-client"), "'/usr/bin/screentime-client' status --json")
        compare(Logic.requestCommand("/c", "30", ""), "'/c' request 30")
        compare(Logic.requestCommand("/c", "day", "  --help; rm -rf ~  "), "'/c' request day --note='--help; rm -rf ~'")
        verify(throws(() => Logic.requestCommand("/c", "45; x", "")))
    }

    function throws(call) {
        try {
            call()
        } catch (e) {
            return true
        }
        return false
    }

    function test_noteLengthCountsCharacters() {
        compare(Logic.noteLength("abc"), 3)
        compare(Logic.noteLength("a\uD83D\uDE00b"), 3)
        compare(Logic.cutNote("x".repeat(250)).length, 200)
        compare(Logic.noteLength(Logic.cutNote("\uD83D\uDE00".repeat(250))), 200)
    }

    function test_requestResult() {
        compare(Logic.requestResult(0, ""), { ok: true, tooSoon: false, message: "" })
        compare(Logic.requestResult(1, "screentime-client: error: too soon\n"),
                { ok: false, tooSoon: true, message: "screentime-client: error: too soon" })
        compare(Logic.requestResult(1, "line one\nnot managed"),
                { ok: false, tooSoon: false, message: "not managed" })
        compare(Logic.requestResult(127, undefined).ok, false)
    }
}
