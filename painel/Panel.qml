import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui

// Liga e desliga o serviço de cópia.
// O comando do systemd é uma lista fixa: nada do celular entra nele.
Panel {
  id: root
  moduleName: "local.telefone"
  ipcTarget: "local.telefone"
  manageIpc: false

  property var anchorItem: null
  property var hostWidget: null
  readonly property var barIdentity: hostWidget || root
  readonly property color foreground: bar ? bar.foreground : Commons.Color.foreground
  readonly property string fontFamily: bar ? bar.fontFamily : Style.font.family
  readonly property string pluginDir: decodeURIComponent(String(Qt.resolvedUrl(".")).replace(/^file:\/\//, "")).replace(/\/$/, "")
  readonly property string helperPath: pluginDir + "/status.py"

  property bool running: false
  property string phone: ""
  property string session: "down"
  property bool smsOn: false
  // -1 segue o serviço. 1 e 0 são o que o interruptor pediu, até o serviço concordar.
  property int _desired: -1
  readonly property bool powerOn: _desired === -1 ? running : _desired === 1
  readonly property bool powerBusy: _desired !== -1

  property bool _statusAgain: false

  function plain(value) {
    return String(value || "").replace(/%/g, "")
  }

  readonly property string sessionLabel: {
    if (session === "ready") return strings.t("phoneReady")
    if (session === "online") return strings.t("phoneOnline")
    if (session === "recovering") return strings.t("phoneRecovering")
    if (session === "silent") return strings.t("phoneSilent")
    return strings.t("phoneDown")
  }

  readonly property string metaLine: {
    if (powerBusy) return strings.t("working")
    if (phone !== "") return plain(phone)
    if (running) return strings.t("noPhone")
    return strings.t("phoneDown")
  }

  function open() {
    root.controller.show()
    root.refresh()
  }

  function openFromHotkey() { root.open() }

  function close() {
    root.controller.hide()
  }

  function toggle() {
    if (root.opened) root.close()
    else root.open()
  }

  function switchPanel(direction) {
    if (root.bar && typeof root.bar.switchPanelFrom === "function")
      return root.bar.switchPanelFrom(root.barIdentity, direction)
    return false
  }

  function refresh() {
    if (helperPath === "/status.py") return
    if (statusProc.running) { _statusAgain = true; return }
    statusProc.running = true
  }

  function applyStatus(raw) {
    var parsed
    try { parsed = JSON.parse(String(raw || "")) } catch (e) { return }
    if (!parsed || typeof parsed !== "object") return
    running = parsed.running === true
    phone = plain(parsed.phone).slice(0, 40)
    var next = String(parsed.session || "down")
    if (next !== "ready" && next !== "online" && next !== "recovering" && next !== "silent") next = "down"
    session = next
    smsOn = parsed.sms === true
    if ((_desired === 1 && running) || (_desired === 0 && !running)) {
      _desired = -1
      powerDeadline.stop()
    }
  }

  function setPower(on) {
    if (powerBusy || powerProc.running) return
    _desired = on ? 1 : 0
    powerProc.command = on
      ? ["systemctl", "--user", "start", "linkmyphone.service"]
      : ["systemctl", "--user", "stop", "linkmyphone.service"]
    powerProc.running = true
    powerDeadline.restart()
  }

  Commons.Translations {
    id: strings
    directory: Qt.resolvedUrl("i18n")
  }

  Process {
    id: statusProc
    command: ["/usr/bin/python3", root.helperPath]
    stdout: StdioCollector {
      id: statusOut
      waitForEnd: true
      onStreamFinished: {
        root.applyStatus(statusOut.text)
        if (root._statusAgain) {
          root._statusAgain = false
          statusProc.running = true
        }
      }
    }
  }

  Process {
    id: powerProc
    onExited: function(exitCode) {
      if (exitCode !== 0) root._desired = -1
      powerDeadline.stop()
      root.refresh()
    }
  }

  Timer {
    interval: 5000
    running: true
    repeat: true
    triggeredOnStart: true
    onTriggered: root.refresh()
  }

  Timer {
    id: powerDeadline
    interval: 20000
    onTriggered: root._desired = -1
  }

  ShellIpc {
    target: root.ipcTarget
    function open(): void { root.open() }
    function close(): void { root.close() }
    function show(): void { root.open() }
    function hide(): void { root.close() }
    function toggle(): void { root.toggle() }
  }

  KeyboardPanel {
    id: panel
    anchorItem: root.anchorItem
    owner: root.barIdentity
    bar: root.bar
    open: root.opened
    centerOnBar: false
    focusTarget: panel.loadedContent
    contentWidth: panel.fittedContentWidth(Math.max(Style.space(300), panel.loadedContent ? panel.loadedContent.implicitWidth : 0))
    contentHeight: panel.fittedContentHeight(panel.loadedContentHeight)

    content: PanelKeyCatcher {
      implicitWidth: Style.space(300)
      implicitHeight: column.implicitHeight
      anchors.fill: parent
      onCloseRequested: root.close()
      onTabRequested: function(direction) { root.switchPanel(direction) }

      Column {
        id: column
        width: parent.width
        spacing: Style.space(14)

        Item {
          id: header
          width: parent.width
          implicitHeight: hero.implicitHeight

          PanelHero {
            id: hero
            width: parent.width
            title: strings.t("title")
            meta: root.metaLine
            detail: root.powerOn ? root.sessionLabel : strings.t("off")
            foreground: root.foreground
            fontFamily: root.fontFamily
            iconOpacity: root.powerOn ? 1 : 0.45
            iconComponent: Component {
              PhoneIcon {
                iconSize: Style.font.display
                color: root.foreground
                live: root.session === "ready"
              }
            }
            trailingControl: Component {
              ToggleSwitch {
                id: powerSwitch
                checked: root.powerOn
                busy: root.powerBusy
                foreground: hero.foreground
                onToggled: root.setPower(!root.powerOn)

                PanelToolTip {
                  visible: powerSwitch.containsMouse
                  text: root.powerOn ? strings.t("turnOff") : strings.t("turnOn")
                  fontFamily: hero.fontFamily
                }
              }
            }
          }
        }

        Text {
          width: parent.width
          textFormat: Text.PlainText
          text: strings.t("link")
          color: Qt.darker(root.foreground, 1.45)
          font.family: root.fontFamily
          font.pixelSize: Style.font.bodySmall
          wrapMode: Text.WordWrap
        }

        Text {
          width: parent.width
          textFormat: Text.PlainText
          text: root.smsOn ? strings.t("smsOn") : strings.t("smsOff")
          color: Qt.darker(root.foreground, 1.45)
          font.family: root.fontFamily
          font.pixelSize: Style.font.bodySmall
          wrapMode: Text.WordWrap
        }

        Text {
          width: parent.width
          textFormat: Text.PlainText
          text: strings.t("startup")
          color: Qt.darker(root.foreground, 1.45)
          font.family: root.fontFamily
          font.pixelSize: Style.font.bodySmall
          wrapMode: Text.WordWrap
        }
      }
    }
  }
}
