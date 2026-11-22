const $ = (id) => document.getElementById(id);
const form = $('auth-form');
const tabs = { signin: $('tab-signin'), signup: $('tab-signup') };
let mode = 'signin';

function setMode(m) {
  mode = m;
  tabs.signin.setAttribute('aria-selected', String(m === 'signin'));
  tabs.signup.setAttribute('aria-selected', String(m === 'signup'));
  $('auth-submit').textContent = m === 'signin' ? 'Sign in' : 'Create account';
  form.password.autocomplete = m === 'signin' ? 'current-password' : 'new-password';
  $('pw-hint').hidden = m === 'signin';
  $('auth-error').hidden = true;
  form.username.focus();
}
tabs.signin.addEventListener('click', () => setMode('signin'));
tabs.signup.addEventListener('click', () => setMode('signup'));

// Only follow same-site paths; the server checks this too.
function nextURL() {
  const next = new URLSearchParams(location.search).get('next') || '/';
  const safe = next.startsWith('/') && !next.startsWith('//') && !next.startsWith('/\\');
  return safe ? next : '/';
}

function showError(msg) {
  $('auth-error').textContent = msg;
  $('auth-error').hidden = false;
}

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  $('auth-error').hidden = true;
  $('auth-submit').disabled = true;
  try {
    const res = await fetch(mode === 'signin' ? '/api/signin' : '/api/signup', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: form.username.value, password: form.password.value }),
    });
    if (res.ok) return location.replace(nextURL());
    const body = await res.json().catch(() => ({}));
    showError(body.error || `Request failed (${res.status})`);
  } catch {
    showError('Could not reach the server.');
  } finally {
    $('auth-submit').disabled = false;
  }
});
