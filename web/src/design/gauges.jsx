// Instrument parts shared by the dashboard and the rack faces: the dial, the
// water drop glyph, the watering bar strip and the department seal.
import React from 'react';
import './gauges.css';

// ---- the dial -------------------------------------------------------------------
// Open-bottom 270° bezel with a faint inner ring, twenty fine ticks with five
// majors, numerals at 0 / 50 / 100, the unit low on the face, the target
// band as a filled sage sector at the rim, and a lollipop needle in oxblood.
// Out of band the face (bezel, ticks, numerals, unit) turns ochre; needle and
// band do not change. No probe: no needle, faint hollow hub, no band.
// value / lo / hi are always 0–100 along the sweep; a dial for another
// quantity (temperature, EC on the shelf detail) passes its own numerals for
// the 0 / 50 / 100 positions and its own spoken label.
export function Dial({ value, lo, hi, active = true, hasBand = true, size = 92, unit = 'VWC', nums: numLabels = ['0', '50', '100'], label }) {
  const cx = size / 2, cy = size / 2, r = size / 2 - 5, start = 135, sweep = 270, sc = size / 84;
  const pol = (deg, rr) => [cx + rr * Math.cos(deg * Math.PI / 180), cy + rr * Math.sin(deg * Math.PI / 180)];
  const arc = (d0, d1, rr) => { const [x0, y0] = pol(d0, rr), [x1, y1] = pol(d1, rr); return `M${x0.toFixed(1)} ${y0.toFixed(1)} A${rr.toFixed(1)} ${rr.toFixed(1)} 0 ${(d1 - d0) > 180 ? 1 : 0} 1 ${x1.toFixed(1)} ${y1.toFixed(1)}`; };
  const v = Math.max(0, Math.min(100, Number(value) || 0));
  // Ochre means dry (below the band); too wet gets its own colour, river, the
  // water colour, so the two faults never read alike.
  const dry = active && hasBand && v < lo;
  const wet = active && hasBand && v > hi;
  const out = dry || wet;
  const acc = dry ? 'var(--ochre-l)' : 'var(--river-l)';
  const FI = out ? acc : 'var(--sink)';
  const FL = out ? acc : 'var(--sline)';
  const FS = out ? acc : 'var(--sline-soft)';
  const FD = out ? acc : 'var(--sdim)';
  const ticks = [];
  for (let i = 0; i <= 20; i++) {
    const deg = start + sweep * (i / 20), major = i % 5 === 0;
    const [x1, y1] = pol(deg, r - 3 * sc), [x2, y2] = pol(deg, r - (major ? 10 : 6) * sc);
    ticks.push(<line key={i} x1={x1.toFixed(1)} y1={y1.toFixed(1)} x2={x2.toFixed(1)} y2={y2.toFixed(1)} stroke={major ? FI : FL} strokeWidth={((major ? 1.3 : 0.7) * sc).toFixed(2)} opacity={out && !major ? 0.6 : 1}/>);
  }
  const nums = [[0, numLabels[0]], [50, numLabels[1]], [100, numLabels[2]]].map(([t, lab]) => { const [x, y] = pol(start + sweep * t / 100, r - 16 * sc); return <text key={t} x={x.toFixed(1)} y={(y + 2.6 * sc).toFixed(1)} textAnchor="middle" fontFamily="Zilla Slab, serif" fontWeight="700" fontSize={(7.5 * sc).toFixed(1)} fill={FD}>{lab}</text>; });
  let band = null;
  if (active && hasBand) {
    const a0 = start + sweep * lo / 100, a1 = start + sweep * hi / 100, ro = r - 0.6 * sc, ri = r - 7.5 * sc;
    const [x0, y0] = pol(a0, ro), [x1, y1] = pol(a1, ro), [xi1, yi1] = pol(a1, ri), [xi0, yi0] = pol(a0, ri);
    const large = (a1 - a0) > 180 ? 1 : 0;
    band = <path d={`M${x0.toFixed(1)} ${y0.toFixed(1)} A${ro.toFixed(1)} ${ro.toFixed(1)} 0 ${large} 1 ${x1.toFixed(1)} ${y1.toFixed(1)} L${xi1.toFixed(1)} ${yi1.toFixed(1)} A${ri.toFixed(1)} ${ri.toFixed(1)} 0 ${large} 0 ${xi0.toFixed(1)} ${yi0.toFixed(1)} Z`} fill="var(--sage-l)" opacity=".55"/>;
  }
  let needle = null;
  if (active) {
    const ndeg = start + sweep * (v / 100);
    const [tx, ty] = pol(ndeg, r - 9 * sc), [bx, by] = pol(ndeg + 180, 9 * sc);
    needle = (
      <g>
        <line x1={bx.toFixed(1)} y1={by.toFixed(1)} x2={tx.toFixed(1)} y2={ty.toFixed(1)} stroke="var(--oxblood-l)" strokeWidth={(1.7 * sc).toFixed(2)} strokeLinecap="round"/>
        <circle cx={bx.toFixed(1)} cy={by.toFixed(1)} r={(2.8 * sc).toFixed(1)} fill="var(--oxblood-l)"/>
        <circle cx={cx} cy={cy} r={(1.6 * sc).toFixed(1)} fill="var(--gauge-face)" stroke="var(--oxblood-l)" strokeWidth={(1.2 * sc).toFixed(2)}/>
      </g>
    );
  }
  return (
    <svg className="gauge-dial" width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-label={active ? (label || `${v} % ${unit}`) : 'no probe'}>
      <path d={arc(start, start + sweep, r)} fill="none" stroke={FL} strokeWidth={(1.2 * sc).toFixed(2)}/>
      <path d={arc(start, start + sweep, r - 3 * sc)} fill="none" stroke={FS} strokeWidth={(0.8 * sc).toFixed(2)}/>
      {band}{ticks}{nums}
      {needle || <circle cx={cx} cy={cy} r={(3 * sc).toFixed(1)} fill="none" stroke="var(--sline)" strokeWidth={(1.2 * sc).toFixed(2)}/>}
      <text x={cx} y={(cy + 16 * sc).toFixed(1)} textAnchor="middle" fontFamily="JetBrains Mono, monospace" fontSize={(6 * sc).toFixed(1)} letterSpacing={(1.2 * sc).toFixed(1)} fill={FD}>{unit}</text>
    </svg>
  );
}

// The water drop: solid while a shelf waters, hollow while it waits.
export function Drop({ hollow }) {
  return (
    <svg className="gauge-drop" viewBox="0 0 10 14" width="9" height="12" aria-hidden="true">
      <path d="M5 0.8 C5 0.8 1 6 1 9.2 A4 4 0 0 0 9 9.2 C9 6 5 0.8 5 0.8 Z"
        fill={hollow ? 'none' : 'currentColor'} stroke={hollow ? 'currentColor' : 'none'} strokeWidth="1.3"/>
    </svg>
  );
}

// watering-event bar strip
export function EventBars({ data, w=820, h=120, pad=28, color='var(--river)' }){
  const innerW=w-pad*2, innerH=h-pad*1.2, n=data.length;
  const max=Math.max(...data,1), bw=innerW/n*0.5;
  return (
    <svg width="100%" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" style={{display:'block'}}>
      <line x1={pad} y1={pad*0.4+innerH} x2={w-pad} y2={pad*0.4+innerH} stroke="var(--rule)" strokeWidth="1"/>
      {data.map((v,i)=>{ const x=pad+innerW*(i/(n-1))-bw/2; const bh=innerH*(v/max); return (
        <rect key={i} x={x} y={pad*0.4+innerH-bh} width={bw} height={bh} fill={color} opacity={v?0.85:0.15}/>
      );})}
    </svg>
  );
}

// Department of Forestry & Fire seal (extracted from the propagation
// manual's front page) — replaces the placeholder tree-in-a-square mark.
export function ForestMark({ size=44 }){
  return (
    <img src={(import.meta.env && import.meta.env.BASE_URL ? import.meta.env.BASE_URL : '/') + 'seal.png'} width={size} height={size} alt="Dept. of Forestry & Fire"
      style={{display:'block', objectFit:'contain'}}/>
  );
}
