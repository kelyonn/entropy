export default function AuthBar({ user, onSignIn, onSignOut, authError, oidcConfigured }) {
  return (
    <div className="flex flex-col items-end gap-1">
      <div className="flex items-center gap-3 text-xs">
        {user ? (
          <>
            <span className="text-ink-muted" title={user.email || user.id}>
              {user.name || user.email || user.id}
            </span>
            <button type="button" onClick={onSignOut} className="text-accent font-medium hover:underline">
              Sign out
            </button>
          </>
        ) : (
          <>
            <span className="text-ink-muted" title="Guest sessions are not saved to a history">
              Guest
            </span>
            {oidcConfigured && (
              <button type="button" onClick={onSignIn} className="text-accent font-medium hover:underline">
                Sign in
              </button>
            )}
          </>
        )}
      </div>
      {authError && <span className="text-xs text-danger">{authError}</span>}
    </div>
  );
}
