// FamFrame WebAuthn Passkey Helper (Face ID, Touch ID, Android Biometrics, Windows Hello)
(function () {
  function b64urlToBuf(str) {
    const pad = '='.repeat((4 - (str.length % 4)) % 4);
    const b64 = (str + pad).replace(/-/g, '+').replace(/_/g, '/');
    const bin = atob(b64);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    return bytes.buffer;
  }

  function bufToB64url(buf) {
    const bytes = new Uint8Array(buf);
    let bin = '';
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }

  window.famFrameRegisterPasskey = async function (name, onError, onBusy) {
    if (!window.PublicKeyCredential) {
      onError('Passkeys are not supported in this browser (requires HTTPS or localhost).');
      return;
    }
    try {
      onBusy(true);
      onError('');
      const beginResp = await fetch('/auth/passkey/register/begin', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name || 'My Device' })
      });
      if (!beginResp.ok) {
        throw new Error((await beginResp.text()) || 'Failed to start passkey registration');
      }
      const opts = await beginResp.json();
      const pk = opts.publicKey;
      pk.challenge = b64urlToBuf(pk.challenge);
      pk.user.id = b64urlToBuf(pk.user.id);
      if (Array.isArray(pk.excludeCredentials)) {
        pk.excludeCredentials = pk.excludeCredentials.map((c) => ({ ...c, id: b64urlToBuf(c.id) }));
      }

      const cred = await navigator.credentials.create({ publicKey: pk });
      if (!cred) throw new Error('Passkey creation was cancelled.');

      const payload = {
        id: cred.id,
        rawId: bufToB64url(cred.rawId),
        type: cred.type,
        response: {
          attestationObject: bufToB64url(cred.response.attestationObject),
          clientDataJSON: bufToB64url(cred.response.clientDataJSON)
        }
      };
      if (typeof cred.response.getTransports === 'function') {
        payload.response.transports = cred.response.getTransports();
      }

      const finResp = await fetch('/auth/passkey/register/finish', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      if (!finResp.ok) {
        throw new Error((await finResp.text()) || 'Passkey verification failed');
      }
      window.location.href = '/account?msg=Passkey+enrolled!+You+can+now+sign+in+with+Face+ID+%2F+biometrics.';
    } catch (err) {
      onBusy(false);
      onError(err && err.message ? err.message : 'Passkey registration cancelled.');
    }
  };

  window.famFrameLoginPasskey = async function (onError, onBusy) {
    if (!window.PublicKeyCredential) {
      onError('Passkeys are not supported in this browser.');
      return;
    }
    try {
      onBusy(true);
      onError('');
      const beginResp = await fetch('/auth/passkey/login/begin', { method: 'POST' });
      if (!beginResp.ok) {
        throw new Error((await beginResp.text()) || 'Could not start passkey sign-in');
      }
      const opts = await beginResp.json();
      const pk = opts.publicKey;
      pk.challenge = b64urlToBuf(pk.challenge);
      if (Array.isArray(pk.allowCredentials)) {
        pk.allowCredentials = pk.allowCredentials.map((c) => ({ ...c, id: b64urlToBuf(c.id) }));
      }

      const assertion = await navigator.credentials.get({ publicKey: pk });
      if (!assertion) throw new Error('Passkey sign-in cancelled.');

      const payload = {
        id: assertion.id,
        rawId: bufToB64url(assertion.rawId),
        type: assertion.type,
        response: {
          authenticatorData: bufToB64url(assertion.response.authenticatorData),
          clientDataJSON: bufToB64url(assertion.response.clientDataJSON),
          signature: bufToB64url(assertion.response.signature),
          userHandle: assertion.response.userHandle ? bufToB64url(assertion.response.userHandle) : ''
        }
      };

      const finResp = await fetch('/auth/passkey/login/finish', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      if (!finResp.ok) {
        throw new Error((await finResp.text()) || 'Passkey sign-in failed');
      }
      const res = await finResp.json();
      window.location.href = res.redirect || '/';
    } catch (err) {
      onBusy(false);
      onError(err && err.message ? err.message : 'Passkey sign-in cancelled.');
    }
  };
})();
