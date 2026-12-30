'use strict'
const $ = id => document.getElementById(id)
function node(tag, text, cls='') {
  const part = document.createElement(tag)
  part.className = cls
  if (text !== undefined) part.textContent = text
  return part
}
function row(title, value) {
  const line = node('div', undefined, 'row')
  line.append(node('h3', title), node('span', value, 'meta mono'))
  return line
}
function segment(id, labels, choose) {
  const buttons = labels.map((label, index) => {
    const b = node('button',label)
    b.onclick = () => { mark(index); choose(index) }
    $(id).append(b)
    return b
  })
  function mark(index) {
    buttons.forEach((b,i)=>b.setAttribute('aria-pressed', String(i===index)))
  }
  mark(0)
  return mark
}
function copyAction(button, read) {
  let timer
  const label = button.textContent
  button.onclick = async () => {
    const text = read()
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      button.textContent = 'Copied'
    } catch {
      const field = node('textarea')
      field.value = text
      field.readOnly = true
      field.setAttribute('aria-label','Select and copy')
      button.closest('section').append(field)
      field.focus()
      field.select()
      field.onblur = () => field.remove()
      button.textContent = 'Select text'
    }
    clearTimeout(timer)
    timer = setTimeout(()=>button.textContent=label,1700)
  }
}
if(matchMedia('(hover:hover) and (prefers-reduced-motion:no-preference)').matches) {
  for (const el of document.querySelectorAll('.glass')) {
    el.addEventListener('pointermove', e => {
      const rect=el.getBoundingClientRect()
      el.style.setProperty('--x',e.clientX-rect.left+'px')
      el.style.setProperty('--y',e.clientY-rect.top+'px')
    })
  }
}

const samples=[
  '{\n  "region": "east",\n  "workers": 8\n}',
  '{\n  "region": "east",\n  "workers":',
  '{\n  "region": "west",\n  "workers": 96\n}'
]
function loadSample(i){$('buffer').value=samples[i]}
const mark=segment('cases',['Valid edit','Partial write','Invalid value'],loadSample)
const history=node('ol')
history.id='events'
$('output').after(history)
$('read').onclick=()=>observe('read')
$('gap').onclick=()=>observe('missing')
$('buffer').oninput=()=>mark(-1)
let step=0
function start(){
  step=0
  history.replaceChildren()
  mark(0)
  loadSample(0)
  observe('reset')
}
function observe(mode){
  const data=call(mode,$('buffer').value)
  if(data.error)return
  $('caption').textContent=data.info
  const text=JSON.stringify(data.value,null,2)
  const card=node('div',undefined,'data')
  const payload=node('pre',text)
  payload.style.marginTop='10px'
  card.append(row('Published value','v'+data.version),payload)
  $('output').append(card)
  const event=node('li')
  event.append(node('span',step===0?'Initial load':'Poll '+step),node('span',data.state+' · v'+data.version))
  step++
  history.prepend(event)
  if(history.children.length>24)history.lastChild.remove()
  history.scrollTop=0
  setExport(text)
}

let engine, exportText = ''
copyAction($('copy'), () => exportText)
function showError(message) {
  $('problem').hidden = !message
  $('problem').textContent = message || ''
}
function call(...args) {
  const data = JSON.parse(window.runExample(...args))
  showError(data.error)
  $('output').replaceChildren()
  $('caption').textContent = ''
  setExport('')
  return data
}
function setExport(text) {
  exportText = text
  $('copy').disabled = !text
}
async function boot() {
  $('controls').inert = true
  $('reset').disabled = true
  $('copy').disabled = true
  try {
    engine = new Go()
    const result = await fetch('engine.wasm')
    if (!result.ok) throw new Error('Failed to fetch the Go module')
    const module = await WebAssembly.instantiate(await result.arrayBuffer(), engine.importObject)
    engine.run(module.instance).catch(() => showError('The Go runtime stopped. Reload this page to start over.'))
    if (!window.runExample) throw new Error('Go is unavailable')
    $('controls').inert = false
    $('reset').disabled = false
    $('reset').onclick = () => start(0)
    start(0)
  } catch {
    $('caption').textContent = ''
    showError('Unable to start Go. Open this page over HTTP in a browser with WebAssembly enabled, then reload.')
  }
}
boot()
