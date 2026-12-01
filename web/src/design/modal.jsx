// The paper modal and the form parts every tab builds from: the modal shell
// with Escape handling, a full-screen lightbox, labelled fields, the number
// and range inputs of the assign modal, and the confirm dialog. Styling is
// in pgui.css (.fx-* / .asg-* / .bt-*).
import React from 'react';

// Escape closes the topmost open modal only. Each modal registers itself
// while mounted; the last to mount is on top.
const escapeStack = [];
function useEscapeToClose(onClose) {
  const ref = React.useRef(onClose);
  ref.current = onClose;
  const closable = !!onClose;
  React.useEffect(() => {
    if (!closable) return undefined;
    const entry = () => ref.current && ref.current();
    escapeStack.push(entry);
    const onKey = (e) => { if (e.key === 'Escape' && escapeStack[escapeStack.length - 1] === entry) entry(); };
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('keydown', onKey);
      const i = escapeStack.indexOf(entry);
      if (i >= 0) escapeStack.splice(i, 1);
    };
  }, [closable]);
}

// The paper modal: backdrop, head (title, optional tag, ×), body and an
// optional foot. Without onClose the modal cannot be dismissed (first-boot
// setup).
export function Modal({ title, tag, onClose, maxWidth, bodyClassName, footer, children }){
  useEscapeToClose(onClose);
  return (
    <div className="fx-back" onClick={onClose}><div className="fx-modal" style={maxWidth ? {maxWidth} : undefined} onClick={e=>e.stopPropagation()}>
      <div className="fx-head"><span className="ttl">{title}</span>{tag != null && <span className="tag">{tag}</span>}{onClose && <span className="x" onClick={onClose}>&times;</span>}</div>
      <div className={'fx-body' + (bodyClassName ? ' ' + bodyClassName : '')}>{children}</div>
      {footer && <div className="fx-foot">{footer}</div>}
    </div></div>
  );
}

// A full-screen picture over the page; Escape or a click closes it.
export function Lightbox({ onClose, children }){
  useEscapeToClose(onClose);
  return <div className="fx-back" onClick={onClose}>{children}</div>;
}

// A labelled form field in the batch and camera forms.
export function Field({ k, children, wide }){
  return <label className={'bt-field' + (wide ? ' wide' : '')}><span className="fx-k">{k}</span>{children}</label>;
}

// A compact typed number field: fits two-up, type or use the arrow keys.
// Clamps on blur so intermediate typing ("6"→"60") is not fought; empty is
// tolerated until blur.
export function NumField({ v, set, min, max, step=1, unit }){
  return (
    <span className="asg-range">
      <input type="number" className="asg-num" value={v} min={min} max={max} step={step}
        onChange={e=>{ const r=e.target.value; if(r===''){ set(''); return; } const n=step<1?parseFloat(r):parseInt(r,10); if(!isNaN(n)) set(n); }}
        onBlur={()=>set(x=>{ const n=Number(x); return isNaN(n)?min:Math.max(min,Math.min(max,n)); })}/>
      {unit && <span className="asg-unit">{unit}</span>}
    </span>
  );
}
// Low–high pair, e.g. a moisture / EC / temperature target band.
export function RangeField({ lo, hi, setLo, setHi, min, max, step=1, unit, ok=true }){
  return (
    <div>
      <div className="asg-range">
        <NumField v={lo} set={setLo} min={min} max={max} step={step}/>
        <span className="asg-dash">to</span>
        <NumField v={hi} set={setHi} min={min} max={max} step={step}/>
        {unit && <span className="asg-unit">{unit}</span>}
      </div>
      {!ok && <div className="fx-warn">Low must be below high</div>}
    </div>
  );
}

// A yes/no question before a state-changing action.
export function Confirm({ title, body, confirmLabel, danger, onConfirm, onCancel }){
  return (
    <Modal title={title} onClose={onCancel} maxWidth="440px"
      footer={<React.Fragment><span className="note"></span><button className="fx-btn" onClick={onCancel}>Cancel</button><button className={'fx-btn '+(danger?'danger':'primary')} onClick={onConfirm}>{confirmLabel||'Confirm'}</button></React.Fragment>}>
      <div style={{fontFamily:'Newsreader',fontSize:'16px',lineHeight:1.5}}>{body}</div>
    </Modal>
  );
}
