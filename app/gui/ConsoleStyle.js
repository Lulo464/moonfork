.pragma library

var background = "#0B0D10"
var surface = "#14171C"
var raised = "#1B1F26"
var control = "#2A2F38"
var accent = "#FFFFFF"
var text = "#F2F4F7"
var muted = "#B4BAC4"
var caption = "#8A919C"
var disabled = "#5C636E"
var outline = "#1AFFFFFF"
var ok = "#4CC38A"
var warning = "#E5A63B"
var error = "#F0616D"
var typeSizes = { display: 40, title: 28, heading: 22, body: 20, secondary: 18, caption: 16 }

function useDesktopSettings(system, navigation) {
    return !system.isGamescopeSession && system.hasDesktopEnvironment &&
            (navigation.connectedGamepads === 0 ||
             (navigation.inputMethod !== "controller" && navigation.inputMethod !== "touch"))
}

function scale(width, height) { return Math.max(0.75, Math.min(3, Math.min(width / 1280, height / 720))) }
// The desktop (mouse and keyboard) layout is denser: 0.75 at the default
// 1280x720 window, growing with larger windows up to 1.5, so a maximised
// window on a big screen is not a small island in the corner.
function compactScale(window) { return Math.max(0.75, Math.min(1.5, 0.75 * Math.min(window.width / 1280, window.height / 720))) }
function windowScale(window) { return window && window.compactDesktop ? compactScale(window) : window ? scale(window.width, window.height) : 1 }
// The desktop settings form is laid out in fixed pixels for the default
// 1280x720 window; it grows with larger windows, up to twice that size.
function desktopScale(window) { return window ? Math.max(1, Math.min(2, Math.min(window.width / 1280, window.height / 720))) : 1 }
function dpx(value, window) { return Math.round(value * desktopScale(window)) }
function px(value, window) { return Math.round(value * windowScale(window)) }
function typePx(value, window) { return Math.round(value * (window && window.compactDesktop ? Math.max(0.8, compactScale(window)) : Math.max(0.875, windowScale(window)))) }
function typeSize(role, window) { return typePx(typeSizes[role] || 20, window) }
function placeholder(source) { return !source || source.toString().indexOf("no_app_image.png") >= 0 }

