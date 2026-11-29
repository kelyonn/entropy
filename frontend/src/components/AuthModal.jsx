import { useEffect, useState } from 'react';
import { oidcConfigured, oidcIsLocal, signInWithOIDC, registerWithOIDC } from '../auth';

const API_URL = import.meta.env.VITE_API_URL || '';

// Ask the server to keep the running sandbox while the browser is away on the
// sign-in page; otherwise it ends five seconds after the page unloads.
async function holdSandbox() {
  const sessionId = new URLSearchParams(window.location.search).get('session_id');
  if (!sessionId) return;
  try {
    await fetch(`${API_URL}/api/session/hold?session_id=${encodeURIComponent(sessionId)}`, {
      method: 'POST',
      headers: { 'X-Guest': '1' },
    });
  } catch {
    /* best effort: sign-in still works, the sandbox may just restart */
  }
}

export default function AuthModal({ onClose }) {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState('');

  useEffect(() => {
    const onKey = (e) => e.key === 'Escape' && onClose();
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const go = async (kind) => {
    setError('');
    setBusy(kind);
    try {
      if (!oidcConfigured) throw new Error('Sign-in is not configured for this deployment.');
      await holdSandbox();
      // Both calls redirect to the identity provider and return here afterwards.
      if (kind === 'register') await registerWithOIDC();
      else await signInWithOIDC();
    } catch (err) {
      setError(err.message || 'Could not reach the sign-in service.');
      setBusy('');
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 p-4"
      role="dialog"
      aria-modal="true"
      aria-labelledby="auth-title"
      onClick={(e) => e.target === e.currentTarget && onClose()}
    >
      <div className="panel w-full max-w-sm p-6">
        <div className="flex items-start justify-between gap-4">
          <div>
            <h2 id="auth-title" className="text-lg font-semibold text-ink">
              Sign in to Entropy
            </h2>
            <p className="mt-1 text-xs text-ink-muted leading-relaxed">
              Signed-in learners keep lab progress across sessions and see their session history. Your current sandbox
              stays open and moves to your account.
            </p>
          </div>
          <button type="button" onClick={onClose} className="text-xs text-ink-muted hover:text-ink">
            Close
          </button>
        </div>

        <div className="mt-5 space-y-2">
          {error && <p className="text-xs text-danger">{error}</p>}
          <button
            type="button"
            onClick={() => go('login')}
            disabled={Boolean(busy)}
            className="w-full rounded-panel bg-accent px-4 py-2 text-sm font-medium text-white hover:opacity-90 disabled:opacity-50"
          >
            {busy === 'login' ? 'Opening sign-in...' : 'Sign in'}
          </button>
          <button
            type="button"
            onClick={() => go('register')}
            disabled={Boolean(busy)}
            className="w-full rounded-panel border border-line bg-surface px-4 py-2 text-sm font-medium text-ink hover:bg-muted disabled:opacity-50"
          >
            {busy === 'register' ? 'Opening sign-up...' : 'Create an account'}
          </button>
        </div>

        {oidcIsLocal && (
          <div className="mt-5 border-t border-line pt-4 text-xs text-ink-muted">
            <div className="font-medium text-ink">Local test account</div>
            <div className="mt-1 font-mono">user@example.com / entropy123</div>
          </div>
        )}
      </div>
    </div>
  );
}
