import QtQuick
import org.kde.plasma.plasma5support as Plasma5Support
import "../code/logic.js" as Logic

// Asks screentime-client: the status every few seconds, and a request when the child sends one.
// Plasma 6 has no QML type that starts a program with an argument list; the Plasma5Support
// "executable" engine is the current way, and it runs one command line through the shell, which
// is why Logic quotes everything it puts in.
Item {
    id: source

    property string clientPath
    property int refreshSeconds: 5

    // The view model of Logic.parseStatus; "unknown" until the first answer.
    property var status: Logic.parseStatus("", new Date())
    property bool requestRunning: false

    // result is Logic.requestResult.
    signal requestFinished(var result)

    readonly property string statusCommand: Logic.statusCommand(clientPath)

    function refresh() {
        if (clientPath === "" || executable.connectedSources.indexOf(statusCommand) >= 0) {
            return
        }
        executable.connectSource(statusCommand)
    }

    function request(span, note) {
        if (requestRunning) {
            return
        }
        requestRunning = true
        executable.connectSource(Logic.requestCommand(clientPath, span, note))
    }

    Timer {
        interval: source.refreshSeconds * 1000
        running: true
        repeat: true
        triggeredOnStart: true
        onTriggered: source.refresh()
    }

    Plasma5Support.DataSource {
        id: executable
        engine: "executable"
        connectedSources: []

        onNewData: (sourceName, data) => {
            disconnectSource(sourceName)
            if (sourceName === source.statusCommand) {
                source.status = Logic.parseStatus(data["stdout"], new Date())
                return
            }
            source.requestRunning = false
            source.requestFinished(Logic.requestResult(data["exit code"], data["stderr"]))
            source.refresh()
        }
    }
}
