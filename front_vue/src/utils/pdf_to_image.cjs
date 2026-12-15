function parsePages(input, count) {
  const seen = new Set()
  for (const part of input.trim().replace(/，/g, ',').split(',')) {
    const m = /^(\d+)(?:\s*[-–]\s*(\d+))?$/.exec(part.trim())
    if (!m) throw new Error('页码格式示例 1,3,5-8')
    const start = Number(m[1]),
      end = Number(m[2] || m[1])
    if (start < 1 || end < start || end > count) throw new Error('页码范围应在 1 至 ' + count + ' 之间')
    for (let i = start; i <= end; i++) seen.add(i)
  }
  return [...seen]
}

function options(source, selected, rotations, settings) {
  const separate = settings.mode === 'separate',
    horizontal = settings.mode === 'horizontal'
  const size =
    settings.unit === 'dpi'
      ? { unit: 'dpi', value: settings.dpi }
      : { unit: 'px', [horizontal ? 'height' : 'width']: settings.pixels }
  const params = {
    source_temp_file_id: source,
    pages: selected.map((number) => ({ number, rotate: rotations[number] || 0 })),
    mode: settings.mode,
    size,
    fit: separate || !settings.align ? 'original' : horizontal ? 'equal_height' : 'equal_width',
    gap_px: separate ? 0 : settings.gap,
    background: settings.background === 'transparent' && settings.format !== 'png' ? 'white' : settings.background,
    format: settings.format,
    include_zip: settings.zip
  }
  if (settings.format !== 'png') params.quality = settings.quality
  return params
}
module.exports = { parsePages, options }
