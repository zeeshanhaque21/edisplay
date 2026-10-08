#!/usr/bin/env python3
"""Tests for the deploy tooling: .env parsing, config rendering and the Scribe dashboard config."""
import importlib.util
import pathlib
import re
import sys
import unittest

HERE = pathlib.Path(__file__).resolve().parent
REPO = HERE.parents[1]
sys.path.insert(0, str(HERE))
import envfile  # noqa: E402
import render_config  # noqa: E402


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, HERE / filename)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


EXAMPLE = envfile.parse((REPO / '.env.example').read_text())
TEMPLATE = (HERE / 'config.yaml').read_text()


class EnvFileTests(unittest.TestCase):
    def test_parse_forms(self):
        v = envfile.parse('# c\nA=1\nexport B = two words # note\nC="x # not a comment"\nD=\nbad line\nE=\'q\'\n')
        self.assertEqual(v, {'A': '1', 'B': 'two words', 'C': 'x # not a comment', 'D': '', 'E': 'q'})

    def test_need_lists_every_missing_name(self):
        with self.assertRaises(SystemExit) as caught:
            envfile.need({'A': '1', 'B': ''}, 'A', 'B', 'C')
        self.assertIn('B, C', str(caught.exception))


class RenderTests(unittest.TestCase):
    def test_only_env_names_are_replaced_and_secrets_survive(self):
        out = render_config.render('a: "${HOST}"\ntoken: "${EDISPLAY_ADMIN_TOKEN}"\n', {'HOST': 'h'})
        self.assertEqual(out, 'a: "h"\ntoken: "${EDISPLAY_ADMIN_TOKEN}"\n')

    def test_comments_are_left_alone(self):
        out = render_config.render('# ${HOST} stays\nkey: ${HOST} # and ${HOST}\n', {'HOST': 'h'})
        self.assertEqual(out, '# ${HOST} stays\nkey: h # and ${HOST}\n')

    def test_prepare_drops_server_secrets_and_blanks_url_in_demo(self):
        v = render_config.prepare({'EDISPLAY_ADMIN_TOKEN': 'x', 'HASS_DEMO': 'true', 'HASS_URL': 'http://ha', 'TIMEZONE': 'Z'})
        self.assertNotIn('EDISPLAY_ADMIN_TOKEN', v)
        self.assertEqual(v['HASS_URL'], '')
        v = render_config.prepare({'HASS_DEMO': 'false', 'HASS_URL': 'http://ha'})
        self.assertEqual(v['HASS_URL'], 'http://ha')

    def test_every_template_reference_is_documented_in_env_example(self):
        refs = {m.group(1) for m in render_config.REF.finditer(re.sub(r'(?m)^\s*#.*$', '', TEMPLATE))}
        missing = sorted(r for r in refs if not r.startswith('EDISPLAY_') and r not in EXAMPLE)
        self.assertEqual(missing, [], '.env.example must define every variable the template uses')

    def test_example_renders_with_nothing_left_over(self):
        out = render_config.render(TEMPLATE, render_config.prepare(EXAMPLE))
        left = {m.group(1) for m in render_config.REF.finditer(out) if not m.group(1).startswith('EDISPLAY_')}
        self.assertEqual(left, set())
        self.assertIn(f'listen: "{EXAMPLE["SCRIBE_BETA_LISTEN"]}"', out)


class DashboardConfigTests(unittest.TestCase):
    def test_config_is_built_from_env_and_carries_the_device_key(self):
        deploy = load('deploy', 'deploy.py')

        class C:
            v = dict(EXAMPLE, SCRIBE_PROXY='socks5h://127.0.0.1:1055', SCRIBE_HIDDEN_CALENDARS='a@x,b@x')
        text = deploy.dashboard_config(C, 'K' * 40)
        lines = text.splitlines()
        self.assertIn(f'base_url={EXAMPLE["SCRIBE_SERVER_URL"]}', lines)
        self.assertIn('proxy=socks5h://127.0.0.1:1055', lines)
        self.assertIn('hidden_calendars=a@x,b@x', lines)
        self.assertIn('sleep_after_seconds=60', lines)
        self.assertIn('access_token=' + 'K' * 40, lines)

    def test_unset_optional_values_are_omitted(self):
        deploy = load('deploy2', 'deploy.py')

        class C:
            v = dict(EXAMPLE, SCRIBE_PROXY='', SCRIBE_SLEEP_AFTER_SECONDS='', SCRIBE_WAKE_AT='', SCRIBE_HIDDEN_CALENDARS='')
        text = deploy.dashboard_config(C, 'K' * 40)
        for key in ('proxy=', 'sleep_after_seconds=', 'wake_at=', 'hidden_calendars='):
            self.assertNotIn(key, text)


if __name__ == '__main__':
    unittest.main()
