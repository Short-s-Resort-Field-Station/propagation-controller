// Sign-in, first-boot setup and operator management, in the paper modal
// language (fx-* classes from pgui.css). `accounts` is the live bridge
// (live/bridges.js): login and setup resolve to the dashboard session.
import React from 'react';
import { Modal } from './modal.jsx';
import { ROLE_NAMES, DEFAULT_ROLE } from '../common/roles.js';

const inputStyle = {
  width: '100%', boxSizing: 'border-box',
  border: '1.5px solid var(--rule)', borderRadius: '3px',
  background: '#00000020', color: 'var(--ink)',
  fontFamily: '"JetBrains Mono", monospace', fontSize: '14px',
  padding: '11px 12px', outline: 'none',
};

// A labelled text input. (Field in modal.jsx wraps any control in a label.)
function TextField({ label, type = 'text', value, onChange, autoFocus, placeholder }) {
  return (
    <div className="fx-field">
      <div className="fx-k">{label}</div>
      <input style={inputStyle} type={type} value={value} autoFocus={autoFocus}
        placeholder={placeholder || ''} onChange={(e) => onChange(e.target.value)} />
    </div>
  );
}

/* ---- Sign in (username + password against the real backend) ---- */
export function SignInModal({ accounts, onSignIn, onClose }) {
  const [username, setUsername] = React.useState('');
  const [password, setPassword] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const submit = () => {
    if (busy) return;
    setBusy(true); setErr('');
    accounts.login(username, password)
      .then((session) => onSignIn(session))
      .catch((e) => { setErr(e.message || 'No reply from the controller.'); setBusy(false); });
  };
  return (
    <Modal title="Sign In" onClose={onClose} maxWidth="400px"
      footer={<React.Fragment>
        <span className="note">Signed actions are logged.</span>
        <button className="fx-btn" onClick={onClose}>Cancel</button>
        <button className="fx-btn primary" onClick={submit} disabled={busy || !username || !password}>
          {busy ? 'Signing in…' : 'Sign In'}
        </button>
      </React.Fragment>}>
      <TextField label="Operator" value={username} onChange={setUsername} autoFocus />
      <div onKeyDown={(e) => { if (e.key === 'Enter') submit(); }}>
        <TextField label="Password" type="password" value={password} onChange={setPassword} />
      </div>
      {err && <div className="fx-warn">{err}</div>}
    </Modal>
  );
}

/* ---- First boot: create the steward account ---- */
export function SetupModal({ accounts, onDone }) {
  const [username, setUsername] = React.useState('');
  const [password, setPassword] = React.useState('');
  const [confirm, setConfirm] = React.useState('');
  const [err, setErr] = React.useState('');
  const [busy, setBusy] = React.useState(false);
  const valid = username.trim().length >= 2 && password.length >= 8 && password === confirm;
  const submit = () => {
    if (!valid || busy) return;
    setBusy(true); setErr('');
    accounts.setup(username.trim(), password)
      .then((session) => onDone(session))
      .catch((e) => { setErr(e.message || 'No reply from the controller.'); setBusy(false); });
  };
  return (
    <Modal title="Unit Setup" tag="First Boot" maxWidth="440px"
      footer={<React.Fragment>
        <span className="note">The rack touchscreen needs no sign-in.</span>
        <button className="fx-btn primary" onClick={submit} disabled={!valid || busy}>
          {busy ? 'Creating…' : 'Create & Sign In'}
        </button>
      </React.Fragment>}>
      <div style={{ fontFamily: 'Newsreader', fontSize: '15px', lineHeight: 1.5, marginBottom: '16px' }}>
        Welcome to Propagation Unit 01. Create the steward account — it holds
        full control of the unit and manages all other operators.
      </div>
      <TextField label="Steward name" value={username} onChange={setUsername} autoFocus placeholder="steward" />
      <TextField label="Password · 8+ characters" type="password" value={password} onChange={setPassword} />
      <div onKeyDown={(e) => { if (e.key === 'Enter') submit(); }}>
        <TextField label="Confirm password" type="password" value={confirm} onChange={setConfirm} />
      </div>
      {password && confirm && password !== confirm && <div className="fx-warn">Passwords do not match</div>}
      {err && <div className="fx-warn">{err}</div>}
    </Modal>
  );
}

/* ---- Operator management (admin) ---- */
const ROLE_OPTIONS = Object.entries(ROLE_NAMES).map(([v, label]) => <option key={v} value={v}>{label}</option>);
const NEW_OPERATOR = { username: '', password: '', role: DEFAULT_ROLE };

export function OperatorsModal({ accounts, onClose, selfName }) {
  const [users, setUsers] = React.useState(null);
  const [err, setErr] = React.useState('');
  const [nu, setNu] = React.useState(NEW_OPERATOR);
  const load = React.useCallback(() => {
    accounts.list().then(setUsers).catch((e) => setErr(e.message || 'Could not read the operators.'));
  }, [accounts]);
  React.useEffect(load, [load]);

  const act = (fn) => fn.then(load).catch((e) => setErr(e.message || 'No reply from the controller.'));
  const add = () => {
    setErr('');
    act(accounts.create(nu.username.trim(), nu.password, nu.role)
      .then(() => setNu(NEW_OPERATOR)));
  };

  return (
    <Modal title="Operators" tag={users ? users.length + ' accounts' : '…'} onClose={onClose} maxWidth="620px"
      footer={<React.Fragment>
        <span className="note">Stewards configure · Growers operate · Viewers observe. The public sees the read-only view without an account.</span>
        <button className="fx-btn" onClick={onClose}>Close</button>
      </React.Fragment>}>
      {users && users.map((u) => (
        <div key={u.username} className="op-row" style={{
          display: 'flex', alignItems: 'center', gap: 12,
          padding: '10px 2px', borderBottom: '1px solid var(--rule-soft)',
          opacity: u.enabled ? 1 : 0.5,
        }}>
          <div style={{ flex: 1 }}>
            <div style={{ fontFamily: 'Newsreader', fontSize: 16 }}>{u.username}
              {u.username === selfName && <span className="fx-k" style={{ display: 'inline', marginLeft: 8 }}>· you</span>}
            </div>
            <div className="fx-k" style={{ margin: '2px 0 0' }}>{ROLE_NAMES[u.role]}{u.enabled ? '' : ' · disabled'}</div>
          </div>
          <select className="fx-select" style={{ width: 'auto', fontSize: 12 }} value={u.role}
            onChange={(e) => act(accounts.update(u.username, { role: e.target.value }))}>
            {ROLE_OPTIONS}
          </select>
          <button className="fx-btn" onClick={() => act(accounts.update(u.username, { enabled: !u.enabled }))}>
            {u.enabled ? 'Disable' : 'Enable'}
          </button>
          <button className="fx-btn" onClick={() => {
            const pw = window.prompt(`New password for ${u.username} (8+ chars):`);
            if (pw) act(accounts.update(u.username, { password: pw }));
          }}>Reset PW</button>
        </div>
      ))}

      <div className="fx-k" style={{ margin: '20px 0 8px' }}>Add operator</div>
      <div className="op-add" style={{ display: 'grid', gridTemplateColumns: '1fr 1fr auto auto', gap: 10, alignItems: 'end' }}>
        <input style={inputStyle} placeholder="Name" value={nu.username}
          onChange={(e) => setNu({ ...nu, username: e.target.value })} />
        <input style={inputStyle} type="password" placeholder="Password (8+)" value={nu.password}
          onChange={(e) => setNu({ ...nu, password: e.target.value })} />
        <select className="fx-select" style={{ width: 'auto' }} value={nu.role}
          onChange={(e) => setNu({ ...nu, role: e.target.value })}>
          {ROLE_OPTIONS}
        </select>
        <button className="fx-btn primary" onClick={add}
          disabled={nu.username.trim().length < 2 || nu.password.length < 8}>Add</button>
      </div>
      {err && <div className="fx-warn" style={{ marginTop: 10 }}>{err}</div>}
    </Modal>
  );
}
