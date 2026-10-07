#!/usr/bin/env python3
import importlib.util
import json
import pathlib
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('prepare', pathlib.Path(__file__).with_name('prepare-env.py'))
prepare = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prepare)


class PrivateKeyTests(unittest.TestCase):
    def test_key_is_private_stable_and_exclusive(self):
        with tempfile.TemporaryDirectory(dir=pathlib.Path(__file__).parent) as directory:
            path = pathlib.Path(directory) / 'key'
            first = prepare.private_key(path)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(first, prepare.private_key(path))
            self.assertGreaterEqual(len(first), 32)

    def test_public_file_and_symlink_are_rejected(self):
        with tempfile.TemporaryDirectory(dir=pathlib.Path(__file__).parent) as directory:
            root = pathlib.Path(directory)
            target = root / 'key'
            target.write_text('FAKE_TEST_KEY')
            target.chmod(0o644)
            with self.assertRaises(ValueError):
                prepare.private_key(target)
            target.chmod(0o600)
            link = root / 'link'
            link.symlink_to(target)
            with self.assertRaises(ValueError):
                prepare.private_key(link)

    def test_empty_existing_key_is_rejected(self):
        with tempfile.TemporaryDirectory(dir=pathlib.Path(__file__).parent) as directory:
            path = pathlib.Path(directory) / 'key'
            path.touch(mode=0o600)
            with self.assertRaises(ValueError):
                prepare.private_key(path)

    def test_fake_environment_separates_admin_and_device(self):
        with tempfile.TemporaryDirectory(dir=pathlib.Path(__file__).parent) as directory:
            root = pathlib.Path(directory)
            client = root / 'client.json'
            token = root / 'calendar-token.json'
            client.write_text(json.dumps({'web': {'client_id': 'FAKE_CLIENT', 'client_secret': 'FAKE_SECRET'}}))
            token.write_text('{}')
            client.chmod(0o600)
            token.chmod(0o600)
            env = prepare.environment(root / 'state', client, token)
            self.assertNotEqual(env['EDISPLAY_ADMIN_TOKEN'], env['EDISPLAY_SCRIBE_BETA_DEVICE_KEY'])
            self.assertEqual(env['EDISPLAY_CALENDAR_CLIENT_ID'], 'FAKE_CLIENT')
            self.assertEqual(env['EDISPLAY_CALENDAR_TOKEN_FILE'], str(token))
            self.assertEqual((root / 'state').stat().st_mode & 0o777, 0o700)


if __name__ == '__main__':
    unittest.main()
