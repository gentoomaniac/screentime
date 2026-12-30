import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami
import org.kde.plasma.components as PlasmaComponents3
import "../code/logic.js" as Logic

// "Request more time": how much, an optional note, Send. The answer of the command shows below.
ColumnLayout {
    id: form

    property bool sending: false
    // The last outcome, as text; empty before the first send.
    property string message
    property bool failed: false

    // span is one of "15", "30", "60", "120", "180", "day".
    signal send(string span, string note)

    function showResult(result) {
        failed = !result.ok
        if (result.ok) {
            message = i18n("Request sent. Your parent will answer it.")
            note.text = ""
        } else if (result.tooSoon) {
            message = i18n("You asked a moment ago. Wait a minute before you ask again.")
        } else {
            message = i18n("The request failed: %1", result.message)
        }
    }

    spacing: Kirigami.Units.smallSpacing

    RowLayout {
        Layout.fillWidth: true

        PlasmaComponents3.ComboBox {
            id: span
            textRole: "text"
            valueRole: "value"
            model: [
                { text: i18n("15 min"), value: "15" },
                { text: i18n("30 min"), value: "30" },
                { text: i18n("1 h"), value: "60" },
                { text: i18n("2 h"), value: "120" },
                { text: i18n("3 h"), value: "180" },
                { text: i18n("Rest of the day"), value: "day" }
            ]
        }

        PlasmaComponents3.TextField {
            id: note
            Layout.fillWidth: true
            placeholderText: i18n("Why? (optional)")
            // Counts characters the way the client does; a longer paste is cut.
            onTextChanged: {
                if (Logic.noteLength(text) > 200) {
                    text = Logic.cutNote(text)
                }
            }
            onAccepted: sendButton.clicked()
        }

        PlasmaComponents3.Label {
            text: Logic.noteLength(note.text) + "/200"
            opacity: 0.7
        }

        PlasmaComponents3.Button {
            id: sendButton
            text: i18n("Send")
            icon.name: "mail-send"
            enabled: !form.sending
            onClicked: form.send(span.currentValue, note.text)
        }
    }

    PlasmaComponents3.Label {
        Layout.fillWidth: true
        visible: form.message !== ""
        text: form.message
        wrapMode: Text.Wrap
        color: form.failed ? Kirigami.Theme.negativeTextColor : Kirigami.Theme.positiveTextColor
    }
}
