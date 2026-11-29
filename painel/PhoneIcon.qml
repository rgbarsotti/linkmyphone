import QtQuick

Item {
  id: root
  property real iconSize: 22
  property color color: "#dddddd"
  property bool live: false

  width: iconSize
  height: iconSize

  Rectangle {
    id: body
    anchors.fill: parent
    anchors.margins: iconSize * 0.06
    radius: iconSize * 0.16
    color: "transparent"
    border.color: root.color
    border.width: Math.max(1.25, iconSize * 0.08)
  }

  Rectangle {
    width: iconSize * 0.34
    height: Math.max(1.4, iconSize * 0.08)
    radius: height / 2
    color: root.color
    anchors.horizontalCenter: body.horizontalCenter
    anchors.bottom: body.bottom
    anchors.bottomMargin: iconSize * 0.12
  }

  Rectangle {
    visible: root.live
    width: Math.max(3, iconSize * 0.18)
    height: width
    radius: width / 2
    color: root.color
    anchors.horizontalCenter: body.horizontalCenter
    anchors.top: body.top
    anchors.topMargin: iconSize * 0.16
  }
}
