const statusMessage = document.getElementById('status');
const picker = document.getElementById('locale');
const spanish = {
  'Sign in · MongoDB Reporting': 'Iniciar sesión · MongoDB Reporting',
  'Language': 'Idioma',
  'Sign in to your workspace': 'Inicia sesión en tu espacio de trabajo',
  'Use the email and password your team gave you.': 'Usa el correo y la contraseña que te dio tu equipo.',
  'Show password': 'Mostrar contraseña',
  'Continue to the console': 'Ir a la consola',
  'Sign out': 'Cerrar sesión',
  'Email address': 'Correo electrónico',
  'Password': 'Contraseña',
  'Sign in': 'Iniciar sesión',
  'Operator access': 'Acceso de operador',
  'For Google Cloud installations, open an operator session from the project checkout.': 'En instalaciones de Google Cloud, abre una sesión de operador desde el repositorio del proyecto.',
  'In Cloud Shell, add': 'En Cloud Shell, añade',
  'and open the single-use link within five minutes.': 'y abre el enlace de un solo uso antes de que transcurran cinco minutos.',
  'Could not sign out. Please try again.': 'No se pudo cerrar la sesión. Inténtalo de nuevo.',
  'Opening your console…': 'Abriendo la consola…',
  'This link expired or has already been used. Sign in below or request a new operator link.': 'Este enlace ha caducado o ya se ha utilizado. Inicia sesión abajo o solicita un nuevo enlace de operador.',
  'Sign in below or request a new operator link.': 'Inicia sesión abajo o solicita un nuevo enlace de operador.',
  'The gateway is unavailable. Try again with a new link.': 'La pasarela no está disponible. Inténtalo de nuevo con otro enlace.',
  'The email or password is incorrect.': 'El correo electrónico o la contraseña son incorrectos.',
  'Too many sign-in attempts. Please wait before trying again.': 'Demasiados intentos de inicio de sesión. Espera antes de volver a intentarlo.',
  'The gateway could not sign you in. Try again.': 'No se pudo iniciar sesión. Inténtalo de nuevo.',
  'The gateway is unavailable. Try again.': 'La pasarela no está disponible. Inténtalo de nuevo.',
  'Enter an email address.': 'Introduce tu correo electrónico.',
  'Enter a valid email address.': 'Introduce un correo electrónico válido.',
  'Enter your password.': 'Introduce tu contraseña.',
  'Request ID': 'ID de solicitud'
};
const labels = Array.from(document.querySelectorAll('[data-i18n]'), node => [node, node.textContent]);
let language = /^es(?:-|$)/i.test(navigator.language) ? 'es' : 'en';
try {
  const saved = localStorage.getItem('mlc.locale');
  if (saved === 'en' || saved === 'es') language = saved;
} catch { /* Browser storage is optional. */ }
let currentMessage = '', currentID = '';
function translate(value) { return language === 'es' ? (spanish[value] || value) : value; }
function showStatus(value, response) {
  currentMessage = value;
  const id = response?.headers.get('X-Request-ID') || '';
  currentID = /^[a-f0-9]{32}$/.test(id) ? id : '';
  renderStatus();
}
function renderStatus() {
  statusMessage.textContent = translate(currentMessage) + (currentID ? ` (${translate('Request ID')} ${currentID})` : '');
}
function updateInput(input) {
  input.setCustomValidity('');
  if (input.validity.valueMissing) input.setCustomValidity(translate(input.type === 'email' ? 'Enter an email address.' : 'Enter your password.'));
  else if (input.validity.typeMismatch) input.setCustomValidity(translate('Enter a valid email address.'));
}
const password = document.getElementById('password');
const reveal = document.getElementById('reveal');
function revealPassword(visible) {
  password.type = visible ? 'text' : 'password';
  reveal.setAttribute('aria-pressed', String(visible));
}
reveal.addEventListener('click', () => revealPassword(password.type === 'password'));
window.addEventListener('pagehide', () => revealPassword(false));
const inputs = document.querySelectorAll('#login input');
for (const input of inputs) {
  input.addEventListener('input', () => input.setCustomValidity(''));
  input.addEventListener('invalid', () => updateInput(input));
}
function renderLanguage() {
  document.documentElement.lang = language;
  picker.value = language;
  reveal.setAttribute('aria-label', translate('Show password'));
  for (const [node, source] of labels) node.textContent = translate(source);
  for (const input of inputs) input.setCustomValidity('');
  renderStatus();
}
picker.addEventListener('change', () => {
  language = picker.value;
  try { localStorage.setItem('mlc.locale', language); } catch { /* Optional. */ }
  renderLanguage();
});
renderLanguage();
// Firefox derives POST Origin from the referrer. Only disclose the public origin root.
// A draft review link must survive the initial redirect to sign-in. Only carry
// known console fragments into the new session.
const returnHash = /^#(?:workspace\?draft=[a-f0-9]{64}|mcp)$/.test(location.hash) ? location.hash : '';
const consolePath = '/admin/' + returnHash;
document.querySelector('#session a').href = consolePath;
const sessionPost = {method:'POST', mode:'same-origin', credentials:'same-origin', referrerPolicy:'same-origin', referrer:location.origin+'/'};
document.getElementById('logout').addEventListener('click', async event => {
  const button = event.currentTarget;
  button.disabled = true;
  try {
    const result = await fetch('/session/logout', sessionPost);
    if (!result.ok) {
      showStatus('Could not sign out. Please try again.', result);
      button.disabled = false;
      return;
    }
    location.replace('/');
  } catch {
    showStatus('Could not sign out. Please try again.');
    button.disabled = false;
  }
});

(async () => {
  const ticket = location.hash.slice(1);
  if (!ticket || returnHash) return;
  history.replaceState(null, '', '/');
  if (!/^[A-Za-z0-9_-]{43}$/.test(ticket)) return;
  showStatus('Opening your console…');
  try {
    const result = await fetch('/session/redeem', {...sessionPost, body:ticket, redirect:'error'});
    if (result.status === 204) { location.replace(consolePath); return; }
    showStatus(result.status === 401 ? 'This link expired or has already been used. Sign in below or request a new operator link.' : 'Sign in below or request a new operator link.', result);
  } catch { showStatus('The gateway is unavailable. Try again with a new link.'); }
})();

document.getElementById('login').addEventListener('submit', async event => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button[type=submit]');
  revealPassword(false);
  button.disabled = true;
  showStatus('');
  try {
    const response = await fetch('/session/login', {
      ...sessionPost, redirect: 'error',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({email: form.email.value.trim(), password: form.password.value})
    });
    if (response.status === 204) { form.password.value = ''; location.replace(consolePath); return; }
    if (response.status === 401) showStatus('The email or password is incorrect.', response);
    else if (response.status === 429) showStatus('Too many sign-in attempts. Please wait before trying again.', response);
    else showStatus('The gateway could not sign you in. Try again.', response);
  } catch { showStatus('The gateway is unavailable. Try again.'); }
  button.disabled = false;
});
