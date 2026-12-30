import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/logic.js" as Logic

// The week as a calendar: a column per weekday, Monday first, with the time of day running down
// from 0 to 24 h. Green blocks are allowed, red ones denied; a day with no allowed window is open
// all day. The budget is under each day, and today has the time used and a line for now.
Item {
    id: week

    // Logic.parseStatus(...).week
    required property var days
    required property int usedMinutes
    property date now: new Date()

    readonly property real axisWidth: Kirigami.Units.gridUnit * 2.5
    readonly property real headerHeight: Kirigami.Units.gridUnit * 1.6
    readonly property real footerHeight: Kirigami.Units.gridUnit * 2.6
    readonly property real spacing: Kirigami.Units.smallSpacing
    readonly property real columnWidth: (width - axisWidth - 6 * spacing) / 7
    readonly property real plotHeight: height - headerHeight - footerHeight
    readonly property var axisHours: [0, 6, 12, 18, 24]
    readonly property int minutesPerDay: 24 * 60

    implicitHeight: Kirigami.Units.gridUnit * 15

    Timer {
        interval: 30000
        running: week.visible
        repeat: true
        onTriggered: week.now = new Date()
    }

    // Hour labels and the lines across the plot.
    Repeater {
        model: week.axisHours

        Item {
            required property int modelData
            readonly property real lineY: week.headerHeight + week.plotHeight * modelData / 24

            Rectangle {
                x: week.axisWidth
                y: parent.lineY
                width: week.width - week.axisWidth
                height: 1
                color: Qt.alpha(Kirigami.Theme.textColor, 0.12)
            }
            PlasmaComponents3.Label {
                x: 0
                y: parent.lineY - height / 2
                width: week.axisWidth - week.spacing
                horizontalAlignment: Text.AlignRight
                text: (modelData < 10 ? "0" : "") + modelData + ":00"
                font.pixelSize: Kirigami.Theme.smallFont.pixelSize
                opacity: 0.7
            }
        }
    }

    Repeater {
        model: week.days

        Item {
            id: column
            required property var modelData
            required property int index

            x: week.axisWidth + index * (week.columnWidth + week.spacing)
            width: week.columnWidth
            height: week.height

            Rectangle {
                visible: column.modelData.isToday
                anchors.fill: parent
                radius: Kirigami.Units.cornerRadius
                color: Qt.alpha(Kirigami.Theme.highlightColor, 0.12)
            }

            PlasmaComponents3.Label {
                width: parent.width
                height: week.headerHeight
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
                text: Qt.locale().dayName(column.modelData.goWeekday, Locale.ShortFormat)
                font.bold: column.modelData.isToday
            }

            Item {
                y: week.headerHeight
                width: parent.width
                height: week.plotHeight
                clip: true

                Rectangle {
                    anchors.fill: parent
                    color: Qt.alpha(Kirigami.Theme.textColor, 0.06)
                }

                Repeater {
                    model: column.modelData.blocks

                    Rectangle {
                        required property var modelData
                        y: parent.height * modelData.start / week.minutesPerDay
                        width: parent.width
                        height: Math.max(1, parent.height * (modelData.end - modelData.start)
                                         / week.minutesPerDay)
                        color: Qt.alpha(modelData.kind === "allowed" ? Kirigami.Theme.positiveTextColor
                                                                     : Kirigami.Theme.negativeTextColor,
                                        modelData.kind === "allowed" ? 0.45 : 0.75)
                    }
                }

                Rectangle {
                    visible: column.modelData.isToday
                    y: parent.height * (week.now.getHours() * 60 + week.now.getMinutes()) / week.minutesPerDay - 1
                    width: parent.width
                    height: 2
                    color: Kirigami.Theme.textColor
                }
            }

            ColumnLayout {
                y: week.headerHeight + week.plotHeight + week.spacing
                width: parent.width
                spacing: 0

                PlasmaComponents3.Label {
                    Layout.fillWidth: true
                    horizontalAlignment: Text.AlignHCenter
                    text: Logic.formatDuration(column.modelData.budgetMinutes)
                    font.bold: true
                }
                PlasmaComponents3.Label {
                    Layout.fillWidth: true
                    visible: column.modelData.isToday
                    horizontalAlignment: Text.AlignHCenter
                    text: i18n("%1 used", Logic.formatDuration(week.usedMinutes))
                    font.pixelSize: Kirigami.Theme.smallFont.pixelSize
                    elide: Text.ElideRight
                    opacity: 0.8
                }
            }
        }
    }
}
