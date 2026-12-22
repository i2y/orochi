"""The part of the package pwdlib that the examples of FastAPI use. It is not for real passwords.

Argon2 is not in the standard library, so hash() uses scrypt, and verify() knows the password of the two hashes that the examples contain.
"""

import base64
import hashlib
import hmac
import os

KNOWN = {
    '$argon2id$v=19$m=65536,t=3,p=4$wagCPXjifgvUFBzq4hqe3w$CYaIb8sB+wtD+Vu/P4uod1+Qof8h+1g7bbDlBID48Rc': 'secret',
    '$argon2id$v=19$m=65536,t=3,p=4$g2/AV1zwopqUntPKJavBFw$BwpRGDCyUHLvHICnwijyX8ROGoiUPwNKZ7915MeYfCE': 'secret2',
}


class PasswordHash:
    @classmethod
    def recommended(cls):
        return cls()

    def hash(self, password, *, salt=None):
        salt = salt or os.urandom(16)
        key = hashlib.scrypt(password.encode(), salt=salt, n=1024, r=8, p=1)
        return '$'.join(['', 'scrypt', *(base64.b64encode(x).decode() for x in (salt, key))])

    def verify(self, password, hash):
        if hash in KNOWN:
            return hmac.compare_digest(password.encode(), KNOWN[hash].encode())
        _, _, salt, _ = hash.split('$')
        return hmac.compare_digest(self.hash(password, salt=base64.b64decode(salt)), hash)
