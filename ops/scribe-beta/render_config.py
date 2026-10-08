#!/usr/bin/env python3
"""Fill the server config template from .env.

  render_config.py [TEMPLATE] > config.yaml

Only ${NAME} references whose NAME is set in .env are replaced. Everything else (the secrets
the server reads from its own environment, such as ${EDISPLAY_ADMIN_TOKEN}) is left for the
server to expand when it starts, so no secret ever appears in the rendered file.
"""
import pathlib
import re
import sys

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import envfile  # noqa: E402

REF = re.compile(r'\$\{([A-Za-z_][A-Za-z0-9_]*)\}')


def prepare(values):
    """The substitution values: .env without the server-side secrets; demo mode needs no HA URL."""
    out = {k: v for k, v in values.items() if not k.startswith('EDISPLAY_')}
    if out.get('HASS_DEMO', '').lower() == 'true':
        out['HASS_URL'] = ''
    return out


def render(template, values):
    """Substitute ${NAME} for names in values, skipping YAML comments (like the server does)."""
    out = []
    for line in template.split('\n'):
        code, hash_, comment = line.partition(' #') if not line.lstrip().startswith('#') else ('', '', line)
        code = REF.sub(lambda m: values[m.group(1)] if m.group(1) in values else m.group(0), code)
        out.append(code + hash_ + comment)
    return '\n'.join(out)


def main():
    template = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else pathlib.Path(__file__).with_name('config.yaml')
    sys.stdout.write(render(template.read_text(), prepare(envfile.load())))


if __name__ == '__main__':
    main()
