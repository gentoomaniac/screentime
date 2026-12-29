#!/bin/sh
# Lists the resource classes of all non-minimised windows through a KWin script over D-Bus.
# A note for limits per app (design/later.md); not used by screentime. The output shows in KWin's debug console.
dbus-send --print-reply --dest=org.kde.KWin /KWin org.kde.KWin.showDebugConsole && \
dbus-send --print-reply --dest=org.kde.KWin /Scripting org.kde.kwin.Scripting.loadScript \
    string:"var list=[]; workspace.windowList().forEach(function(w) {
        if (!w.minimized) { list.push(w.resourceClass); }
    }); console.log('APPS_DATA:' + list.join(','));" && \
dbus-send --print-reply --dest=org.kde.KWin /Scripting/Script0 org.kde.kwin.Script.run && \
dbus-send --print-reply --dest=org.kde.KWin /Scripting/Script0 org.kde.kwin.Script.stop
