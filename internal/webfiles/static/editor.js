// Resaltado de sintaxe no editor da web de ficheiros (de momento Markdown).
// Mellora progresiva: sen JS queda o <textarea> de sempre. Debaixo del vai
// un <pre> coas mesmas medidas que repinta o texto con cores; o textarea
// queda enriba, con texto transparente e o cursor visible. Só cores (sen
// negriñas nin cursivas), para non mover ningún carácter.
(function () {
  'use strict';
  var ta = document.querySelector('textarea[data-resaltar="markdown"]');
  // Con textos moi grandes, repintar en cada tecla sería lento.
  if (!ta || ta.value.length > 200000) return;

  var cs = getComputedStyle(ta);
  var wrap = document.createElement('div');
  wrap.className = 'resaltado';
  var pre = document.createElement('pre');
  pre.setAttribute('aria-hidden', 'true');
  [
    'fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'lineHeight', 'letterSpacing', 'wordSpacing',
    'tabSize', 'textIndent', 'paddingTop', 'paddingLeft', 'paddingBottom', 'boxSizing',
    'borderTopWidth', 'borderRightWidth', 'borderBottomWidth', 'borderLeftWidth', 'borderRadius'
  ].forEach(function (p) { pre.style[p] = cs[p]; });
  // A barra de desprazamento do textarea quítalle ancho e alto: marxe de
  // máis no pre para que ambos poidan chegar ao mesmo final.
  pre.style.paddingRight = 'calc(' + cs.paddingRight + ' + 24px)';
  pre.style.backgroundColor = cs.backgroundColor;
  wrap.style.margin = cs.margin;
  ta.style.margin = '0';
  ta.parentNode.insertBefore(wrap, ta);
  wrap.appendChild(pre);
  wrap.appendChild(ta);
  wrap.classList.add('activo');

  function esc(s) {
    return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }
  function span(c, s) { return '<span class="md-' + c + '">' + s + '</span>'; }

  // Elementos dentro dunha liña (texto xa escapado), nunha soa pasada para
  // que non se aniñen: código, imaxes e ligazóns, negriña, cursiva e
  // enderezos.
  var enLiña = /(`+)[^`]*?\1|!?\[[^\]\n]*\]\([^)\n]*\)|(\*\*|__)(?=\S)(?:.*?\S)\2|(\*|_)(?=[^\s*_])(?:.*?[^\s*_])?\3(?![*\w])|&lt;(?:https?:|mailto:)[^\s&]*&gt;|https?:\/\/[^\s<&]+/g;
  function inline(s) {
    return s.replace(enLiña, function (m, tics, forte, suave) {
      if (tics) return span('code', m);
      if (forte) return span('b', m);
      if (suave) return span('i', m);
      if (m.charAt(0) === '[' || m.charAt(0) === '!') {
        var i = m.indexOf('](');
        return span('a', m.slice(0, i + 1)) + span('u', m.slice(i + 1));
      }
      return span('u', m);
    });
  }

  var valla = /^ {0,3}(```|~~~)/;
  function linea(l, st) {
    var m;
    if (st.valla) {
      if (valla.test(l)) st.valla = false;
      return span('code', l);
    }
    if (valla.test(l)) {
      st.valla = true;
      return span('code', l);
    }
    if (/^ {0,3}#{1,6}(\s|$)/.test(l)) return span('h', l);
    if (/^ {0,3}([-*_])( *\1){2,} *$/.test(l)) return span('hr', l);
    if ((m = /^( {0,3}(?:&gt; ?)+)(.*)$/.exec(l))) return span('q', m[1]) + span('q', inline(m[2]));
    if ((m = /^(\s*)([-*+]|\d{1,9}[.)])(\s+)(\[[ xX]\]\s)?(.*)$/.exec(l))) {
      return m[1] + span('l', m[2]) + m[3] + (m[4] ? span('l', m[4]) : '') + inline(m[5]);
    }
    return inline(l);
  }

  function sync() {
    pre.scrollTop = ta.scrollTop;
    pre.scrollLeft = ta.scrollLeft;
  }
  function pinta() {
    var st = { valla: false };
    // Liñas de máis ao final: o último salto e a barra horizontal do textarea.
    pre.innerHTML = ta.value.split('\n').map(function (l) { return linea(esc(l), st); }).join('\n') + '\n\n\n';
    sync();
  }
  var pendente = false;
  ta.addEventListener('input', function () {
    if (pendente) return;
    pendente = true;
    requestAnimationFrame(function () { pendente = false; pinta(); });
  });
  ta.addEventListener('scroll', sync);
  pinta();
})();
