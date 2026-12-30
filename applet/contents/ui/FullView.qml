import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/logic.js" as Logic

// What opens on a click: the week's rules, the grant and the open request, and the way to ask for
// more time.
ColumnLayout {
    id: full

    // The view model of Logic.parseStatus.
    required property var status
    property bool requestRunning: false
    property alias requestFormOpen: requestToggle.checked
    property date now: new Date()

    // The outcome of the last send (Logic.requestResult), or null.
    property var requestResult: null

    signal sendRequest(string span, string note)

    onRequestResultChanged: {
        if (requestResult) {
            requestForm.showResult(requestResult)
        }
    }

    function clockTime(date) {
        return date.toLocaleTimeString(Qt.locale(), Locale.ShortFormat)
    }

    function spanText(minutes) {
        return minutes === 0 ? i18n("the rest of the day") : Logic.formatDuration(minutes)
    }

    readonly property string headline: {
        switch (status.state) {
        case "unmanaged": return i18n("Your screen time is not limited.")
        case "managed": return status.minutesLeft > 0
            ? i18n("%1 left today", Logic.formatDuration(status.minutesLeft))
            : i18n("No time left today")
        default: return i18n("Screen time unknown")
        }
    }

    readonly property string grantText: {
        if (status.state !== "managed" || status.grant === null) {
            return ""
        }
        return status.grant.counts
            ? i18n("Unlocked until %1, counts toward the limit", clockTime(status.grant.until))
            : i18n("Unlocked until %1, doesn't count", clockTime(status.grant.until))
    }

    readonly property string requestText: {
        const request = status.request
        if (status.state !== "managed" || !request) {
            return ""
        }
        switch (request.state) {
        case "approved":
            return i18n("Your request was approved: %1", spanText(status.answer ? status.answer.spanMinutes : request.spanMinutes))
        case "denied":
            return i18n("Your request for %1 was denied", spanText(request.spanMinutes))
        default:
            return i18n("You asked for %1, waiting for an answer", spanText(request.spanMinutes))
        }
    }

    Layout.preferredWidth: Kirigami.Units.gridUnit * 34
    spacing: Kirigami.Units.largeSpacing

    Kirigami.Heading {
        Layout.fillWidth: true
        level: 2
        text: full.headline
    }

    WeekView {
        Layout.fillWidth: true
        visible: full.status.state === "managed"
        days: full.status.state === "managed" ? full.status.week : []
        usedMinutes: full.status.state === "managed" ? full.status.usedMinutes : 0
        now: full.now
    }

    PlasmaComponents3.Label {
        Layout.fillWidth: true
        visible: text !== ""
        text: full.grantText
        color: Kirigami.Theme.positiveTextColor
        wrapMode: Text.Wrap
    }

    PlasmaComponents3.Label {
        Layout.fillWidth: true
        visible: text !== ""
        text: full.requestText
        wrapMode: Text.Wrap
        color: full.status.request && full.status.request.state === "denied"
            ? Kirigami.Theme.negativeTextColor : Kirigami.Theme.textColor
    }

    PlasmaComponents3.Button {
        id: requestToggle
        visible: full.status.state === "managed"
        text: i18n("Request more time")
        icon.name: "appointment-new"
        checkable: true
    }

    RequestForm {
        id: requestForm
        Layout.fillWidth: true
        visible: requestToggle.visible && requestToggle.checked
        sending: full.requestRunning
        onSend: (span, note) => full.sendRequest(span, note)
    }
}
