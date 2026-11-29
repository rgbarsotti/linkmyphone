import QtQuick
import qs.Commons
import qs.Ui

// Ícone da barra. O painel é a vista: ligado ou não, e a cópia desta máquina.
BarWidget {
  id: root
  moduleName: "local.telefone"

  function injectPanel() {
    var target = panelLoader.item
    if (!target) return
    if ("bar" in target) target.bar = root.bar
    if ("settings" in target) target.settings = root.settings
    if ("anchorItem" in target) target.anchorItem = button
    if ("hostWidget" in target) target.hostWidget = root
  }

  function togglePanel() {
    if (panelLoader.item && panelLoader.item.toggle) panelLoader.item.toggle()
  }

  readonly property bool opened: panelLoader.item ? panelLoader.item.opened === true : false
  readonly property bool serviceOn: panelLoader.item ? panelLoader.item.powerOn === true : false
  readonly property bool sessionReady: panelLoader.item ? panelLoader.item.session === "ready" : false

  function open() {
    if (panelLoader.item && panelLoader.item.openFromHotkey) panelLoader.item.openFromHotkey()
  }

  function close() {
    if (panelLoader.item && panelLoader.item.close) panelLoader.item.close()
  }

  readonly property bool popoutSwitchClosing: panelLoader.item ? panelLoader.item.popoutSwitchClosing === true : false

  function closeForPopoutSwitch() {
    if (panelLoader.item) panelLoader.item.closeForPopoutSwitch()
  }

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight

  onBarChanged: injectPanel()
  onSettingsChanged: injectPanel()

  Loader {
    id: panelLoader
    active: true
    source: Qt.resolvedUrl("Panel.qml")
    visible: false
    onLoaded: {
      root.injectPanel()
      Qt.callLater(root.injectPanel)
    }
  }

  BarIconButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    tooltipText: ""
    iconComponent: Component {
      Item {
        opacity: root.serviceOn ? 1 : 0.38
        PhoneIcon {
          x: (parent.width - width) / 2
          y: (parent.height - height) / 2
          iconSize: 16
          color: button.foreground
          live: root.sessionReady
        }
      }
    }
    onPressed: function(b) { if (b === Qt.LeftButton) root.togglePanel() }
  }
}
