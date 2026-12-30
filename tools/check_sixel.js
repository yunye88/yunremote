// Sixel / Kitty 解码自检：把 index.html 里的解码函数抠出来，在 node 里跑一遍，
// 检查算出来的像素和尺寸对不对（不依赖浏览器，也不改生产代码）。
const fs = require('fs');
const path = process.argv[2];
const html = fs.readFileSync(path, 'utf8');

const start = html.indexOf('    const SIXEL_DEF');
const end = html.indexOf('    function isWide(cp)');
if (start < 0 || end < 0) { console.error('找不到解码函数'); process.exit(1); }
let src = html.slice(start, end);

// 被测代码依赖的浏览器环境，这里给最小 stub
const stubs = `
let charW = 8, lineH = 18;
let cur = {x:0, y:0};
let imgLayer = {children:[], appendChild(){}};
let imgOffBase = 0, kittyBuf = '';
function lineFeed(){ if(cur.y < 200) cur.y++; }
function schedule(){}
let lastDraw = null;
function drawImageEl(el, wPx, hPx, cw, chh){
  lastDraw = {w: wPx, h: hPx, cw: cw, chh: chh, px: el._px || null, w0: el.width, h0: el.height};
}
class ImageData2 {
  constructor(px, w, h){ this.data = px; this.width = w; this.height = h; }
}
const ImageData = ImageData2;
function makeCanvas(){
  const c = { width: 0, height: 0, _px: null, style: {}, dataset: {}, className: '' };
  c.getContext = () => ({ putImageData(id){ c._px = id.data; } });
  return c;
}
const document = { createElement(){ return makeCanvas(); } };
`;
const runner = stubs + src + `
// 被测源码里有自己的 drawImageEl，这里覆盖回捕获版
drawImageEl = function(el, wPx, hPx, cw, chh){
  lastDraw = {w: wPx, h: hPx, cw: cw, chh: chh, px: el._px || null, w0: el.width, h0: el.height};
};
function px(canvas, x, y){
  const d = canvas._px; const o = (y * canvas.width + x) * 4;
  return [d[o], d[o+1], d[o+2], d[o+3]];
}
// --- 用例 1：4 列 x 12 行的纯红色块 ---
const sixel = '"1;1;4;12#0;2;100;0;0!4~-!4~';
sixelImage(sixel);
if(!lastDraw){ console.error('SIXEL 没画出来'); process.exit(1); }
if(lastDraw.w0 !== 4 || lastDraw.h0 !== 12){ console.error('尺寸错', lastDraw.w0, lastDraw.h0); process.exit(1); }
const c1 = px({_px:lastDraw.px, width:lastDraw.w0}, 0, 0);
if(c1[0] !== 255 || c1[1] !== 0 || c1[3] !== 255){ console.error('颜色错', c1); process.exit(1); }
console.log('SIXEL ok  ' + lastDraw.w0 + 'x' + lastDraw.h0 + ' → ' + lastDraw.cw + '列 x ' + lastDraw.chh + '行, 色', c1.slice(0,3).join(','));
const yBefore = cur.y;

// --- 用例 2：Kitty 直接给 RGBA（f=32, 2x2）---
lastDraw = null;
const raw = [255,0,0,255, 0,255,0,255, 0,0,255,255, 255,255,0,255];
const b64 = Buffer.from(raw).toString('base64');
kittyImage('Gf=32,s=2,v=2;' + b64);
if(!lastDraw){ console.error('KITTY 没画出来'); process.exit(1); }
if(lastDraw.w0 !== 2 || lastDraw.h0 !== 2){ console.error('KITTY 尺寸错', lastDraw.w0, lastDraw.h0); process.exit(1); }
const k1 = lastDraw.px ? lastDraw.px.slice(0,4) : null;
console.log('KITTY ok  ' + lastDraw.w0 + 'x' + lastDraw.h0 + ' → ' + lastDraw.cw + '列 x ' + lastDraw.chh + '行');

// --- 用例 3：Kitty 分块（m=1 两段）---
lastDraw = null;
const half = b64.slice(0, 8), rest = b64.slice(8);
kittyImage('Gf=32,s=2,v=2,m=1;' + half);
kittyImage('Gf=32,s=2,v=2;' + rest);
if(!lastDraw){ console.error('KITTY 分块没拼起来'); process.exit(1); }
console.log('KITTY 分块 ok');

// --- 用例 4：非 sixel 的 DCS（xtversion 回复）应被忽略 ---
lastDraw = null;
dcsPayload('>|XTerm(370)');
if(lastDraw){ console.error('把非 sixel 的 DCS 当图了'); process.exit(1); }
console.log('非 sixel DCS 正确忽略');
console.log('全部通过');
`;

fs.writeFileSync(path + '.sixel-test.js', runner, 'utf8');
try {
  require('child_process').execFileSync('node', [path + '.sixel-test.js'], {stdio:'inherit'});
} finally {
  fs.unlinkSync(path + '.sixel-test.js');
}
