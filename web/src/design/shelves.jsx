// Shelf Management: one card per growing shelf, with its dial, readings and
// the buttons that open the assign modal or confirm a disable or clear (the
// dashboard shell owns those modals).
import React from 'react';
import { STATUS } from './vocabulary.js';
import { Dial } from './gauges.jsx';
import { SHELF } from '../common/status.js';

// A shelf's species on the website and phone: the first two, then
// "+ N others" opening the rest. The touch panel shows only two.
function SpeciesLine({ s, className = 'nm' }){
  const [open, setOpen] = React.useState(false);
  const more = s.speciesMore || [];
  return (
    <div className={className}>
      {s.species}{s.latin ? <em className="lat"> {s.latin}</em> : null}
      {more.length > 0 && (
        <span className="sp-more">
          <button type="button" className="sp-more-btn" aria-expanded={open} onClick={(e)=>{ e.stopPropagation(); setOpen(!open); }}>
            + {more.length} {more.length === 1 ? 'other' : 'others'} {open ? '▴' : '▾'}
          </button>
          {open && (
            <ul className="sp-more-list">
              {more.map((x)=><li key={x.name}>{x.name}{x.latin ? <em className="lat"> {x.latin.charAt(0) + x.latin.slice(1).toLowerCase()}</em> : null}</li>)}
            </ul>
          )}
        </span>
      )}
    </div>
  );
}

// Lighting is rack-wide: every active card shows the same relay and on time.
// The card's buttons only open things: onOpenAssign and onOpenEdit open the
// assign modal, onEnable acts, onAskDisable and onAskClear open a confirm.
function ShelfCard({ s, rack, onOpenAssign, onOpenEdit, onEnable, onAskDisable, onAskClear, access }){
  const meta = STATUS[s.status] || STATUS[SHELF.INACTIVE];
  const readonly = !access.canConfigure; // shelf settings are admin-only server-side
  // What a locked button says: sign in, or this needs a Steward.
  const locked = (what) => (!access.signedIn ? 'Sign in to ' + what : 'Steward only');
  return (
    <div className={'scard'+(s.active?'':' inactive')}>
      <div className="stripe" style={{background:s.stripe}}></div>
      <div className="sc-top">
        <div className="sc-no">{s.n}<small>SHELF</small></div>
        <div className="sc-sp">
          <SpeciesLine s={s}/>
          <div className="sc-badge" style={{color:meta.inkCol}}>{s.status}</div>
        </div>
      </div>
      {s.active ? (
        <React.Fragment>
          {/* The touch screen's dial with the three readings beside it. */}
          <div className="sc-dial">
            <Dial value={s.moisture} lo={s.lo} hi={s.hi} active={!!s.probe} hasBand={s.hasRule!==false} size={104}/>
            <div className="reads">
              <div><div className="k">Moisture</div><div className="v">{s.probe ? s.moisture : '—'}<small>%VWC</small></div><div className="b">{s.hasRule===false ? 'target · not set' : `target ${s.lo}–${s.hi}`}</div></div>
              <div><div className="k">Root Zone Temp</div><div className="v">{s.temp>0 ? s.temp : '—'}<small>°F</small></div><div className="b">{s.tempBand ? `band ${s.tempBand[0]}–${s.tempBand[1]}` : 'band · not set'}</div></div>
              <div><div className="k">Substrate EC</div><div className="v">{s.ec!=null ? s.ec : '—'}<small style={{textTransform:'none'}}>µS/cm</small></div><div className="b">{s.ecBand ? `band ${s.ecBand[0]}–${s.ecBand[1]}` : 'band · not set'}</div></div>
            </div>
          </div>
          <div className="sc-foot">
            <div><div className="k">Lighting</div><div className="v">{rack.lightOn?'On · '+rack.lightSchedule.on:'Off'}</div></div>
            <div>
              <div className="k">Last Water</div>
              <div className="v">{s.lastWater}</div>
              {s.lastWaterDate && <div className="k" style={{marginTop:3,letterSpacing:'0.08em'}}>{s.lastWaterDate}</div>}
            </div>
            <div><div className="k">Last cycle</div><div className="v">{s.usage}</div></div>
          </div>
          <div style={{padding:'0 18px 16px',display:'flex',gap:8}}>
            <button className="fx-btn" style={{flex:1}} disabled={readonly}
              onClick={()=>onOpenEdit(s)}>
              {readonly ? locked('edit') : 'Edit Shelf ›'}
            </button>
            {/* Manual override: pause this shelf's sensors and valve. */}
            {!readonly &&
              <button className="fx-btn" onClick={()=>onAskDisable(s)}>Disable</button>}
          </div>
        </React.Fragment>
      ) : s.assigned ? (
        // A paused shelf: assigned but disabled (automation off).
        <div style={{padding:'22px 18px'}}>
          <div style={{fontFamily:'Newsreader',fontStyle:'italic',color:'var(--char)',fontSize:'15px',lineHeight:1.4,textAlign:'center'}}>
            Automation paused — sensors &amp; valve disabled for Shelf {s.n}. Readings are ignored and no cycles will fire.
          </div>
          <div style={{display:'flex',gap:8,marginTop:'14px'}}>
            <button className="fx-btn primary" style={{flex:1}} disabled={readonly}
              onClick={()=>onEnable(s)}>
              {readonly ? locked('enable') : 'Enable Shelf'}
            </button>
            {!readonly &&
              <button className="fx-btn danger" onClick={()=>onAskClear(s)}>Clear Bay</button>}
          </div>
        </div>
      ) : (
        <div style={{padding:'26px 18px 22px',textAlign:'center'}}>
          <div style={{fontFamily:'Newsreader',fontStyle:'italic',color:'var(--char)',fontSize:'15px',lineHeight:1.4}}>
            Bay available — assign a specimen group to bring Shelf {s.n} online.
          </div>
          <button className="fx-btn" style={{marginTop:'14px'}} disabled={readonly} onClick={()=>onOpenAssign(s)}>
            {readonly ? locked('assign') : 'Assign Specimen'}
          </button>
        </div>
      )}
    </div>
  );
}

export function ShelvesTab({ shelves, ...card }){
  return (
    <div>
      <div className="db-h">
        <div className="ttl">Shelf Management</div>
        <div className="sub">One card per growing shelf · bays 01–03</div>
      </div>
      <div className="shelf-grid">
        {shelves.map(s=> <ShelfCard key={s.n} s={s} {...card}/> )}
      </div>
    </div>
  );
}
