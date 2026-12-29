// Passed to the reader as a function, never injected into a message.
// Only the first rule belongs to Mailvell. Leave the sender's cascade intact.
function adaptColors(doc, original) {
  "use strict";
  const defaults = doc.styleSheets[0]?.cssRules[0];
  if (defaults?.selectorText !== ":where(html)") return null;
  const dark = defaults.style.cssText;
  const light = "color-scheme:light;background:#fff;color:#18181b";
  const paper = [24,24,27], white = [255,255,255], black = [0,0,0];
  const changes = [], colors = new Map(), pairs = new Map();
  const css = rgb => "rgb("+rgb.join(",")+")";

  // Computed sRGB values include hex, named colors, variables and HSL.
  // Leave wide-gamut colors and complex compositing to the sender.
  function parse(value) {
    if (!colors.has(value)) {
      const m = /^rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)$/.exec(value);
      colors.set(value, m && [+m[1],+m[2],+m[3],Number(m[4] ?? 1)]);
    }
    return colors.get(value);
  }
  function mix(a,b,t) {
    return [0,1,2].map(i => Math.round(a[i]+(b[i]-a[i])*t));
  }
  function linear(channel) {
    const x = channel/255;
    return x <= .04045 ? x/12.92 : ((x+.055)/1.055)**2.4;
  }
  function luminance([r,g,b]) {
    return .2126*linear(r)+.7152*linear(g)+.0722*linear(b);
  }
  function foreground(value,bg) {
    const key = value+"/"+bg;
    if (pairs.has(key)) return pairs.get(key);
    const fg = parse(value);
    if (!fg || !fg[3]) return null;
    const base = luminance(bg)+.05;
    function contrast(c) {
      const ratio = (luminance(c)+.05)/base;
      return Math.max(ratio,1/ratio);
    }
    let result = null;
    const visible = mix(bg,fg,fg[3]);
    if (contrast(visible)<4.5) {
      const end = base > .229 ? black : white;
      if (base < .11 && Math.max(...visible)-Math.min(...visible)<12) {
        result = luminance(fg)<.085 ? [244,244,245] : [175,181,192];
      } else {
        // Keep the hue of links and brand colors. Aim above the minimum
        // where possible, without turning all colored text into white.
        const target = Math.min(6,contrast(end));
        let lo = 0, hi = 1;
        for (let i=0;i<8;i++) {
          const mid = (lo+hi)/2;
          if (contrast(mix(visible,end,mid))>=target) hi=mid;
          else lo=mid;
        }
        result = mix(visible,end,hi);
      }
    }
    pairs.set(key,result);
    return result;
  }

  function plan() {
    // Bound synchronous work before first paint. Discard a partial plan
    // rather than applying only half of a long table.
    const root = doc.documentElement;
    if (root.getElementsByTagName("*").length>4096) return false;
    const deadline = performance.now()+40;
    const contexts = new Map();
    const walker = doc.createTreeWalker(root,NodeFilter.SHOW_ELEMENT);
    let count = 0;
    for (let el=root;el;el=walker.nextNode()) {
      if (++count%64===0 && performance.now()>deadline) return false;
      const parent = contexts.get(el.parentElement);
      let bg = el===root ? paper : parent?.bg;
      if (!bg || el===doc.head) continue;
      const s = doc.defaultView.getComputedStyle(el);
      if (s.backgroundImage!=="none" || el.hasAttribute("data-mailvell-background") ||
          s.mixBlendMode!=="normal" || s.opacity==="0") continue;
      const fill = parse(s.backgroundColor);
      if (!fill) continue;
      const edits = [];
      if (fill[3]) {
        bg = mix(bg,fill,fill[3]);
        // Only remap neutral paper surfaces. Keep colored labels, CTA
        // backgrounds and image-only table cells on their original canvas.
        if (fill[3]===1 && Math.min(...bg)>=180 && Math.max(...bg)-Math.min(...bg)<=22 &&
            !el.matches("a,img,span,mark") && !el.firstElementChild?.matches("img:only-child,picture:only-child")) {
          bg = Math.min(...bg)>=248 ? paper : [39,39,42];
          edits.push(["background-color",css(bg)]);
        }
      }
      // A parent with direct text can also supply the inherited color of
      // a child on a different background. Keep a readable original there.
      let adjusted = parent?.color === s.color && parent.adjusted;
      if (Array.prototype.some.call(el.childNodes,n=>n.nodeType===3 && /\S/.test(n.data))) {
        const fg = foreground(s.color,bg);
        if (fg || adjusted) edits.push(["color",fg ? css(fg) : s.color]);
        adjusted = !!fg;
      }
      contexts.set(el,{bg,color:s.color,adjusted});
      if (luminance(bg)<.12) {
        for (const side of ["Top","Right","Bottom","Left"]) {
          const prop = "border"+side;
          if (s[prop+"Style"]==="none") continue;
          const line = parse(s[prop+"Color"]);
          if (line && line[3]===1 && Math.min(...line.slice(0,3))>=180) {
            edits.push(["border-"+side.toLowerCase()+"-color","#3a3a40"]);
          }
        }
      }
      if (edits.length) changes.push({el,edits,before:el.getAttribute("style")});
    }
    return true;
  }

  function apply(useOriginal) {
    defaults.style.cssText = useOriginal ? light : dark;
    for (const {el,edits,before} of changes) {
      if (useOriginal) {
        if (before===null) el.removeAttribute("style");
        else el.setAttribute("style",before);
      } else {
        for (const [property,value] of edits) el.style.setProperty(property,value,"important");
      }
    }
  }
  if (!plan()) {
    defaults.style.cssText = light;
    return null;
  }
  if (original) defaults.style.cssText = light;
  else apply(false);
  return apply;
}
