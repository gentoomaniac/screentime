import QtQuick
import QtQuick.Layouts
import QtQuick.Shapes
import org.kde.kirigami as Kirigami
import "../code/logic.js" as Logic

// The panel: a ring like a clock face that empties as the time runs down, the time left in it.
// Without limits, or without an answer, the neutral icon.
Item {
    id: compact

    // The view model of Logic.parseStatus.
    required property var status

    signal clicked

    readonly property bool showsTime: status.state === "managed"
    readonly property real side: Math.min(width, height)
    readonly property real strokeWidth: Math.max(2, side * 0.12)
    readonly property color ringColor: {
        switch (status.level) {
        case "out": return Kirigami.Theme.negativeTextColor
        case "attention": return Kirigami.Theme.neutralTextColor
        default: return Kirigami.Theme.highlightColor
        }
    }

    Layout.minimumWidth: height
    Layout.minimumHeight: Kirigami.Units.iconSizes.small

    Kirigami.Icon {
        anchors.fill: parent
        visible: !compact.showsTime
        source: Qt.resolvedUrl("../icons/screentime-symbolic.svg")
        isMask: true
        color: Kirigami.Theme.textColor
        opacity: compact.status.state === "unknown" ? 0.6 : 1
    }

    Shape {
        id: ring
        visible: compact.showsTime
        anchors.centerIn: parent
        width: compact.side
        height: compact.side
        preferredRendererType: Shape.CurveRenderer

        readonly property real radius: (compact.side - compact.strokeWidth) / 2

        ShapePath {
            // An empty ring would show nothing of the negative colour: at 0 the track takes it.
            strokeColor: compact.status.level === "out" ? compact.ringColor
                                                        : Qt.alpha(Kirigami.Theme.textColor, 0.2)
            strokeWidth: compact.strokeWidth
            fillColor: "transparent"
            PathAngleArc {
                centerX: ring.width / 2
                centerY: ring.height / 2
                radiusX: ring.radius
                radiusY: ring.radius
                startAngle: -90
                sweepAngle: 360
            }
        }

        ShapePath {
            strokeColor: compact.ringColor
            strokeWidth: compact.strokeWidth
            fillColor: "transparent"
            capStyle: ShapePath.RoundCap
            PathAngleArc {
                centerX: ring.width / 2
                centerY: ring.height / 2
                radiusX: ring.radius
                radiusY: ring.radius
                startAngle: -90
                sweepAngle: compact.showsTime ? 360 * compact.status.ringFraction : 0
            }
        }
    }

    Text {
        visible: compact.showsTime
        anchors.centerIn: parent
        width: compact.side - 2 * compact.strokeWidth - 2
        horizontalAlignment: Text.AlignHCenter
        text: compact.showsTime ? Logic.formatLeft(compact.status.minutesLeft) : ""
        color: Kirigami.Theme.textColor
        font.pixelSize: compact.side * 0.34
        font.bold: true
        fontSizeMode: Text.Fit
        minimumPixelSize: 6
    }

    // An active grant: a dot in the corner.
    Rectangle {
        visible: compact.showsTime && compact.status.grant !== null
        width: compact.side * 0.3
        height: width
        radius: width / 2
        x: ring.x + ring.width - width
        y: ring.y
        color: Kirigami.Theme.positiveTextColor
        border.width: 1
        border.color: Kirigami.Theme.backgroundColor
    }

    MouseArea {
        anchors.fill: parent
        onClicked: compact.clicked()
    }
}
