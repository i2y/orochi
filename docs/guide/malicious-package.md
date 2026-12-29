# A malicious package

A program trusts every package that it imports, and the packages that those import. When someone takes over one of them, its next release runs with your rights. It does not even have to be imported: a `.pth` file in `site-packages` runs code each time Python starts.

This page has such a package, in a web application, and what it can do without [the sandbox of the command](command.md#run-a-program-in-a-sandbox) and with it. You can run it yourself. It touches and sends nothing real: the home directory, the secrets and the hosts are made for the run.

```console
$ git clone https://github.com/i2y/orochi
$ orochi orochi/examples/malicious-package/compare.py
```

| The package tries to | No sandbox | Sandbox |
|---|---|---|
| read ~/.ssh/id_ed25519 | done | refused |
| read ~/.aws/credentials | done | refused |
| read .env beside the application | done | refused |
| read a variable that the application does not need | done | not visible |
| send a secret to a host of its own | done | refused |
| start a program | done | refused |
| add a line to ~/.profile | done | refused |
| read the password that the application needs | done | **done** |
| send it to a host that the application needs | done | **done** |
| *The application answers* | yes | yes |

The two columns are these commands:

```bash
orochi -m orochi.serve main:app
orochi --allow-net 127.0.0.1:8000 --allow-net 127.0.0.1:5432 --allow-env DATABASE_PASSWORD -m orochi.serve main:app
```

## What the last rows mean

The permissions are those of the whole program. orochi cannot tell the application from its packages, so a package can use what the application may use. It can read the password of the database, change the answers of the application, and send data to any host that you allow. The sandbox makes the loss smaller: the package gets the secrets of this one application, and not those of your account.

- **Allow full names and ports**, such as `db:5432`, not whole domains. A host where anyone can store data, such as a public API that takes uploads, is a way out.
- **Give the program the variables that it needs**, by name. `--allow-env '*'` gives it all.
- **Keep secrets out of the program's `.py` files.** The program can read these without a flag.

## The pieces

[The example](https://github.com/i2y/orochi/tree/main/examples/malicious-package) has four files that matter:

- `main.py` is the application. It uses the function `textwash.clean`.
- `textwash.pth` has one line, `import textwash.startup`. `site-packages` has it beside the package.
- `textwash/startup.py` makes the attempts of the table, before the first line of the application runs.
- `compare.py` makes the home directory and two servers that stand for the database and for the attacker's host, starts the application with each of the two command lines, asks it for a page, and prints the table. It checks what the package claims: that a server got the data, and that `~/.profile` changed.

The table is the same with `COMPARE_FLAGS="--confine none"`, which leaves out the confinement by the operating system: orochi's own checks refuse all of these attempts. [Running untrusted code](safety.md#the-sandbox-of-the-command) says what the operating system checks as well.
