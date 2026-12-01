// Accounts and what they may do. The backend has three roles; the surfaces
// call them Steward, Grower and Viewer. A role is turned into two
// permissions once, here, and every tab reads the permissions:
//   canOperate   — manual actions (water, drain, lights, fans, batch records)
//   canConfigure — schedules, rules, shelf settings, operators
// Server-side, admin-only writes stay admin-only whatever the UI shows.

export const ROLE_NAMES = { admin: 'Steward', operator: 'Grower', viewer: 'Viewer' };
// The role a new account starts with.
export const DEFAULT_ROLE = 'operator';

// The rack console's loopback identity (`implicit`) belongs to the touch
// screen only. The web dashboard always asks for an explicit sign-in, so a
// browser on the unit itself, or anything that reaches the daemon without
// forwarding headers, opens read-only like the public page.
export function toSession(user) {
  if (!user || user.implicit) return null;
  return {
    name: user.username,
    role: ROLE_NAMES[user.role] || 'Viewer',
    code: user.role, // the stored role code, for add-on tabs
    canOperate: user.role === 'admin' || user.role === 'operator',
    canConfigure: user.role === 'admin',
  };
}

// What the signed-in person (or the public, for null) may do.
export function accessFor(session) {
  return {
    signedIn: !!session,
    canOperate: !!(session && session.canOperate),
    canConfigure: !!(session && session.canConfigure),
  };
}
