import QtQuick
import org.kde.plasma.plasmoid
import "../code/logic.js" as Logic

PlasmoidItem {
    id: root

    readonly property var screenTime: statusSource.status
    property var lastRequestResult: null

    // The panel shows the ring; a click opens the full view in a popup.
    preferredRepresentation: compactRepresentation
    Plasmoid.icon: "screentime"

    toolTipMainText: i18n("Screen Time")
    toolTipSubText: {
        switch (screenTime.state) {
        case "unmanaged": return i18n("Your screen time is not limited")
        case "managed": return tooltipForManaged()
        default: return i18n("Screen time unknown")
        }
    }

    function tooltipForManaged() {
        if (screenTime.minutesLeft <= 0) {
            return i18n("No time left today")
        }
        const left = i18n("%1 left today", Logic.formatDuration(screenTime.minutesLeft))
        if (!screenTime.allowed || screenTime.nextChange === null) {
            return left
        }
        return i18n("%1, until %2", left, screenTime.nextChange.toLocaleTimeString(Qt.locale(), Locale.ShortFormat))
    }

    StatusSource {
        id: statusSource
        clientPath: Plasmoid.configuration.clientPath
        onRequestFinished: result => root.lastRequestResult = result
    }

    compactRepresentation: CompactView {
        status: root.screenTime
        onClicked: root.expanded = !root.expanded
    }

    fullRepresentation: FullView {
        status: root.screenTime
        requestRunning: statusSource.requestRunning
        requestResult: root.lastRequestResult
        onSendRequest: (span, note) => statusSource.request(span, note)
    }
}
