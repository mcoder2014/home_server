function widthFor(preferred, viewport) {
    return Math.max(200, Math.min(520, viewport - 680, Math.round(preferred)))
}

function normalizeSearch(value) {
    const raw = value.trim()
    const path = raw.match(/^(?:https?:\/\/[^/]+)?\/p\/([^/?#]+)/i)
    return path ? '/p/' + path[1] : raw
}

module.exports = {widthFor, normalizeSearch}
