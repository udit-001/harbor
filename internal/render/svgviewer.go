package render

// SVGView is the view-family stage for .svg artifacts: the raw bytes are
// fetched same-origin and injected as live DOM into a zoom/pan stage, so the
// drawing gets the viewer affordances a bare SVG document never has — fit,
// 100%, ± zoom, % readout, drag-to-pan, ⌘-wheel — instead of rendering at
// whatever size the file's intrinsic dimensions happen to want. The stored
// file is never touched: /raw keeps serving the source bytes (pop-out), this
// view is derived on every read.
//
// The SVG stays real DOM in a real document (not an <img>), so the shell's
// comment capture, jump-to-anchor, and what-changed tour keep working against
// it; rects are read live so highlights track any scale. A <base href> pins
// relative references inside the drawing (linked images, fonts) to the raw
// endpoint, exactly where they resolved when served as a bare document.
func SVGView(meta PageMeta, rawURL string) string {
	return `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + esc(meta.Title) + `</title>
` + ThemeBootScript + `
<base href="` + e(rawURL) + `">
<style>
  ` + ThemeTokens() + `
  :root{--stage:#ffffff;--stage2:#f2f3f5;--tint:color-mix(in srgb,var(--acc) 16%,transparent)}
  [data-theme="dark"]{--stage:#3b4252;--stage2:#333846}
  html,body{margin:0;height:100%}
  body{font:500 12px Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;color:var(--text)}
  #stage{position:absolute;inset:0;overflow:auto;background:var(--stage);cursor:grab;outline:none}
  #stage.panning{cursor:grabbing}
  /* The shell arms gather mode by setting body cursor to crosshair (html-page
     convention). The stage's grab cursor would override it — mirror the arm
     state onto the stage so the crosshair shows over the drawing too. */
  #stage.picking{cursor:crosshair}
  #stage.picking.panning{cursor:grabbing}
  #sizer{display:flex;padding:28px;box-sizing:border-box;width:-moz-fit-content;width:fit-content;min-width:100%;min-height:100%}
  /* Faint checkerboard behind the drawing only — makes transparency legible
     without turning the whole stage into a texture. Auto margins center the
     board when it's smaller than the stage without clipping scroll range
     when it's larger. */
  #board{position:relative;margin:auto;background:
    conic-gradient(var(--stage2) 25%,transparent 0 50%,var(--stage2) 0 75%,transparent 0) 0 0/16px 16px;
    user-select:none;-webkit-user-select:none;line-height:0;border-radius:2px}
  #board svg{display:block}
  /* Hand-drawn art is stroke-only: with the default visiblePainted hit-testing,
     fill:none interiors are transparent, so clicking "inside" a shape fell
     through to the canvas backdrop — you could only pick a shape by threading
     its 2px stroke. visibleFill makes the geometric interior hittable, so
     picking and hover preview aim at shapes, not through them. */
  #board svg path,#board svg rect,#board svg circle,#board svg ellipse,
  #board svg polygon,#board svg polyline,#board svg line,#board svg text{pointer-events:visibleFill}
  /* Highlight mirror: the shell marks hovered/picked shapes with cp-* classes.
     SVG shapes can't paint outline/box-shadow, so every marked shape gets an
     HTML overlay box in #board carrying the SAME treatment html pages get —
     2px accent outline, tint ring on anchors. Overlays live in board space,
     so native scroll and zoom keep them aligned with no event plumbing. */
  .hb{position:absolute;pointer-events:none;display:none;border-radius:2px;box-sizing:border-box}
  .hb-hover{border:2px solid var(--acc)}
  .hb-anchored,.hb-jump,.hb-cf{border:2px solid var(--acc);box-shadow:0 0 0 2px var(--tint)}
  .hb-pin{border:2px dashed rgba(191,97,106,.9)}
  #err{position:absolute;inset:0;display:flex;align-items:center;justify-content:center;text-align:center;
    font-size:13.5px;line-height:1.7;background:var(--stage)}
  #err[hidden]{display:none}
  #err a{color:var(--acc)}
  /* Floating control cluster — same visual family as the shell's cf-btn. */
  .zt{position:fixed;right:16px;bottom:16px;z-index:10;display:flex;align-items:center;gap:2px;
    background:var(--surface);border:1px solid var(--border);border-radius:999px;padding:3px;
    box-shadow:0 1px 3px rgba(0,0,0,.14);opacity:.92;transition:opacity .12s ease}
  .zt:hover,.zt:focus-within{opacity:1}
  .zt button{border:0;background:transparent;color:var(--text);border-radius:999px;cursor:pointer;
    font:600 12px Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;
    min-width:30px;height:26px;padding:0 8px;display:grid;place-items:center;font-variant-numeric:tabular-nums}
  .zt button:hover{background:var(--stage2);color:var(--strong)}
  .zt button:focus-visible{outline:2px solid var(--acc);outline-offset:1px}
  .zt i{width:1px;height:16px;background:var(--border);margin:0 3px}
</style></head><body>
<div id="stage" tabindex="0" role="application" aria-label="Drawing viewer — zoom with buttons or Ctrl+scroll, drag to pan">
  <div id="sizer"><span id="board" hidden></span></div>
  <div id="err" hidden>Could not display this drawing.<br><a href="` + e(rawURL) + `" target="_blank" rel="noopener">Open the raw file</a></div>
</div>
<div class="zt" id="zt" hidden>
  <button id="zOut" title="Zoom out" aria-label="Zoom out">−</button>
  <button id="zVal" title="Actual size" aria-label="Actual size">100%</button>
  <button id="zIn" title="Zoom in" aria-label="Zoom in">+</button>
  <i></i>
  <button id="zFit" title="Fit to window" aria-label="Fit to window">Fit</button>
</div>
<script>
(function(){
  var RAW = ` + "`" + rawURL + "`" + `;
  var stage = document.getElementById('stage');
  var board = document.getElementById('board');
  var zt = document.getElementById('zt');
  var zVal = document.getElementById('zVal');

  var natW = 0, natH = 0;   // natural (100%) size in px
  var scale = 1;
  var mode = 'fit';         // 'fit' re-fits on resize; 'free' holds scale
  var MIN = 0.05, MAX = 32;

  function fail(){ document.getElementById('err').hidden = false; }

  // CSS px per unit. Print units (pt/pc/in/cm/mm/Q) are common in matplotlib
  // and Illustrator exports; reading them as plain numbers put "640pt" at 75%
  // of its real size while the label said 100%. Font-relative units (em/ex)
  // depend on a size we don't know, so they count as unspecified.
  var UNITS = { px:1, pt:96/72, pc:16, in:96, cm:96/2.54, mm:96/25.4, q:96/101.6 };
  function numAttr(el, name){
    var v = el.getAttribute && el.getAttribute(name);
    if(!v) return NaN;
    var m = /^\s*([-+]?\d*\.?\d+(?:[eE][-+]?\d+)?)\s*([a-z%]*)\s*$/.exec(String(v));
    if(!m) return NaN;
    var unit = m[2].toLowerCase(), n = parseFloat(m[1]);
    if(unit === '%' || !(unit in UNITS)) return NaN; // percentage/font units say nothing about px
    n *= UNITS[unit];
    return isFinite(n) && n > 0 ? n : NaN;
  }

  // What the browser will actually honor, not what the attribute says. A
  // viewBox with a non-numeric component ("x 0 100 100") is dropped by the
  // parser; the old hand parse accepted it and the drawing never scaled.
  function liveViewBox(svg){
    try{
      var vb = svg.viewBox && svg.viewBox.baseVal;
      if(vb && vb.width > 0 && vb.height > 0) return { w: vb.width, h: vb.height };
    }catch(_){}
    return null;
  }

  // cache:'no-cache' — live-sync reloads this view when the file changes;
  // never show a stale drawing from heuristic caching.
  fetch(RAW, { credentials:'same-origin', cache:'no-cache' })
    .then(function(r){ if(!r.ok) throw new Error('fetch '+r.status); return r.text(); })
    .then(function(text){
      var doc = new DOMParser().parseFromString(text, 'image/svg+xml');
      if(doc.querySelector('parsererror')) throw new Error('parse');
      var svg = doc.documentElement;
      if(!svg || svg.nodeName.toLowerCase() !== 'svg') throw new Error('not svg');

      // Natural size from the source, before anything is stripped: explicit
      // width/height, else the viewBox box. Percentages say nothing about px.
      var srcW = numAttr(svg, 'width'), srcH = numAttr(svg, 'height');

      // Our style.width/height owns display size — drop intrinsic sizing attrs,
      // then mount into the visible board (getBBox below needs real layout).
      svg.removeAttribute('width');
      svg.removeAttribute('height');
      board.hidden = false;
      var live = document.importNode(svg, true);
      board.appendChild(live);

      var vb = liveViewBox(live);
      natW = srcW || (vb && vb.w) || 0;
      natH = srcH || (vb && vb.h) || 0;

      // Still no size? Measure the drawn bounds once laid out.
      if(!natW || !natH){
        try{
          var b = live.getBBox();
          if(b.width > 0 && b.height > 0){
            natW = natW || Math.ceil(b.x + b.width);
            natH = natH || Math.ceil(b.y + b.height);
          }
        }catch(_){}
      }
      if(!natW || !natH){ natW = natW || 300; natH = natH || 150; } // UA default

      // No viewBox means user units stay 1:1 with CSS px: sizing the element
      // below its content only clipped it (the outer svg hides overflow), so
      // fit/zoom did nothing. Synthesize one from the natural size so our
      // style.width/height scales the drawing instead of cropping it.
      if(!vb) live.setAttribute('viewBox', '0 0 ' + natW + ' ' + natH);

      zt.hidden = false;
      apply(initialScale());
    })
    .catch(fail);

  function pad(){ return 56; } // sizer padding, both sides
  // Fit shrinks oversized drawings but never inflates small ones (a 300px
  // icon should not fill a 1000px stage). One rule for load, resize, and the
  // Fit button — they used to disagree: load capped at 1, resize did not.
  function fitScale(){
    var w = Math.max(80, stage.clientWidth - pad());
    var h = Math.max(80, stage.clientHeight - pad());
    return Math.min(1, w / natW, h / natH);
  }
  function initialScale(){ return fitScale(); }

  function apply(s){
    scale = Math.min(MAX, Math.max(MIN, s));
    var svg = board.querySelector('svg');
    if(!svg) return;
    svg.style.width = (natW * scale) + 'px';
    svg.style.height = (natH * scale) + 'px';
    zVal.textContent = label(scale);
    if(typeof syncMirrors === 'function') syncMirrors();
  }
  function label(s){
    var p = s * 100;
    return (p < 10 ? Math.round(p * 10) / 10 : Math.round(p)) + '%';
  }

  function setMode(m, s){
    mode = m;
    if(m === 'fit') apply(fitScale()); else apply(s);
  }

  // Centering when smaller than the stage comes from #sizer's flex margins;
  // keep scroll anchored near the top-left of the drawing after refits.
  function clampScroll(){
    stage.scrollLeft = Math.max(0, stage.scrollLeft);
    stage.scrollTop = Math.max(0, stage.scrollTop);
  }

  document.getElementById('zIn').addEventListener('click', function(){ setMode('free', scale * 1.25); });
  document.getElementById('zOut').addEventListener('click', function(){ setMode('free', scale / 1.25); });
  zVal.addEventListener('click', function(){ setMode('free', 1); clampScroll(); });
  document.getElementById('zFit').addEventListener('click', function(){ setMode('fit'); clampScroll(); });

  // Ctrl/⌘+wheel zooms toward the cursor; plain wheel pans natively.
  stage.addEventListener('wheel', function(ev){
    if(!ev.ctrlKey && !ev.metaKey) return;
    ev.preventDefault();
    var rect = board.getBoundingClientRect();
    var fx = (ev.clientX - rect.left) / scale;
    var fy = (ev.clientY - rect.top) / scale;
    setMode('free', scale * Math.exp(-ev.deltaY * 0.0022));
    // Keep the point under the cursor under the cursor.
    requestAnimationFrame(function(){
      var r2 = board.getBoundingClientRect();
      stage.scrollLeft += fx * scale - (ev.clientX - r2.left);
      stage.scrollTop += fy * scale - (ev.clientY - r2.top);
    });
  }, { passive:false });

  // Drag to pan (native scrollbars stay available too). A 3px threshold lets
  // plain clicks through untouched, so comment element-picking still lands.
  var pan = null, swallowNext = null;
  stage.addEventListener('pointerdown', function(ev){
    if(ev.button !== 0) return;
    if(swallowNext){ window.removeEventListener('click', swallowNext, true); swallowNext = null; } // no click followed the last drag
    pan = { x: ev.clientX, y: ev.clientY, sl: stage.scrollLeft, st: stage.scrollTop, moved:false };
  });
  window.addEventListener('pointermove', function(ev){
    if(!pan) return;
    var dx = ev.clientX - pan.x, dy = ev.clientY - pan.y;
    if(!pan.moved && Math.hypot(dx, dy) < 3) return;
    pan.moved = true;
    stage.classList.add('panning');
    stage.scrollLeft = pan.sl - dx;
    stage.scrollTop = pan.st - dy;
  });
  window.addEventListener('pointerup', function(){
    if(pan && pan.moved){
      setMode('free', scale); // a manual pan means "hold my scale"
      // The browser still fires a click after a same-target drag. Swallow that
      // one click so a pan never lands as an element pick or a comment anchor.
      // The shell listens in the capture phase on this document, so the
      // suppression has to sit one level up: window capture runs first.
      window.removeEventListener('click', swallowNext, true);
      swallowNext = function swallow(ev){
        ev.stopPropagation(); ev.preventDefault();
        window.removeEventListener('click', swallow, true); swallowNext = null;
      };
      window.addEventListener('click', swallowNext, true);
    }
    pan = null;
    stage.classList.remove('panning');
  });
  // Pointers cancelled mid-drag (browser takes a touch gesture) end the pan
  // too; otherwise a stale pan keeps re-scrolling on later pointer moves.
  window.addEventListener('pointercancel', function(){
    pan = null;
    stage.classList.remove('panning');
  });

  // Double-click toggles fit ⇄ actual size.
  board.addEventListener('dblclick', function(ev){
    ev.preventDefault();
    if(mode === 'fit') setMode('free', 1); else setMode('fit');
    clampScroll();
  });

  // Keyboard: +/- zoom, 0 fit, 1 actual size (when the stage has focus).
  stage.addEventListener('keydown', function(ev){
    if(ev.key === '+' || ev.key === '=') { setMode('free', scale * 1.25); ev.preventDefault(); }
    else if(ev.key === '-' || ev.key === '_') { setMode('free', scale / 1.25); ev.preventDefault(); }
    else if(ev.key === '0') { setMode('fit'); clampScroll(); ev.preventDefault(); }
    else if(ev.key === '1') { setMode('free', 1); clampScroll(); ev.preventDefault(); }
  });

  // Fit tracks the window while in fit mode; free zoom just gains/loses canvas.
  window.addEventListener('resize', function(){ if(mode === 'fit') apply(fitScale()); });

  // Mirror the shell's pick-mode cursor (body{cursor:crosshair}) onto the stage.
  var bodyObs = new MutationObserver(function(){
    stage.classList.toggle('picking', document.body.style.cursor === 'crosshair');
  });
  bodyObs.observe(document.body, { attributes:true, attributeFilter:['style'] });

  // ── Highlight mirror ── see the .hb CSS note. The shell adds cp-* classes to
  // shapes; this mirrors each onto an overlay box. Runs on class mutations and
  // after every zoom/fit re-layout; scroll needs nothing (overlays scroll with
  // the board).
  var MIRROR = [
    ['cp-hover', 'hb-hover'], ['cp-anchored', 'hb-anchored'], ['cp-jump', 'hb-jump'],
    ['cp-collect-pin', 'hb-pin'], ['cf-hl', 'hb-cf']
  ];
  var MIRROR_SEL = 'svg .cp-hover,svg .cp-anchored,svg .cp-jump,svg .cp-collect-pin,svg .cf-hl';
  var mirrors = new Map();
  var mo = new MutationObserver(syncMirrors);
  mo.observe(board, { subtree:true, childList:true, attributes:true, attributeFilter:['class'] });

  function syncMirrors(){
    mo.disconnect();               // our own writes must not re-trigger us
    var live = board.querySelectorAll(MIRROR_SEL);
    var seen = new Set();
    for(var i = 0; i < live.length; i++){
      var el = live[i];
      seen.add(el);
      var o = mirrors.get(el);
      if(!o){ o = { div: document.createElement('div') }; board.appendChild(o.div); mirrors.set(el, o); }
      var cls = 'hb';
      for(var j = 0; j < MIRROR.length; j++){ if(el.classList.contains(MIRROR[j][0])) cls += ' ' + MIRROR[j][1]; }
      var br = board.getBoundingClientRect(), er = el.getBoundingClientRect();
      // hover hugs the shape (html uses outline-offset:-2); anchors sit just
      // outside (+1) with room for the 2px tint ring.
      var hover = cls.indexOf('hb-hover') >= 0, g = hover ? 2 : -3;
      o.div.className = cls;
      o.div.style.display = 'block';
      o.div.style.left = (er.left - br.left + g) + 'px';
      o.div.style.top = (er.top - br.top + g) + 'px';
      o.div.style.width = (er.width - g * 2) + 'px';
      o.div.style.height = (er.height - g * 2) + 'px';
    }
    mirrors.forEach(function(o, el){
      if(!seen.has(el)){ o.div.parentNode && o.div.parentNode.removeChild(o.div); mirrors.delete(el); }
    });
    mo.observe(board, { subtree:true, childList:true, attributes:true, attributeFilter:['class'] });
  }
})();
</script></body></html>`
}
