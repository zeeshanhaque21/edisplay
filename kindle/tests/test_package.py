import json
from pathlib import Path
import unittest
import xml.etree.ElementTree as ET


APP = Path(__file__).resolve().parents[1] / "edisplay-kindle"


class PackageTest(unittest.TestCase):
    def _script(self, action: str) -> Path:
        # The action is `sh <script> [args...]`; validate the script token, not
        # the trailing flag, so an entry may carry a mode argument.
        tokens = action.split()
        self.assertEqual(tokens[0], "sh", "KUAL actions must invoke a script via sh")
        return APP / tokens[1]

    def test_kual_menu(self):
        config = ET.parse(APP / "config.xml").getroot()
        menu = config.find("./menus/menu")
        self.assertIsNotNone(menu, "KUAL requires <menus><menu type='json'>")
        self.assertEqual(menu.attrib["type"], "json")
        contents = json.loads((APP / menu.text).read_text())
        self.assertTrue(contents["items"], "KUAL menu must not be empty")
        self.assertEqual(contents["items"][0]["name"], "edisplay Kindle")
        for item in contents["items"][0]["items"]:
            self.assertTrue(item["action"].split())
            self.assertTrue(self._script(item["action"]).is_file(),
                            f"missing script for action: {item['action']}")

    def test_menu_offers_both_front_ends_truthfully(self):
        # LOW-C13: the dashboard and the legacy image viewer must be separate,
        # truthfully labelled entries, and the dashboard action must pass an
        # explicit mode flag so no label implies the dashboard while launching
        # the image client.
        contents = json.loads((APP / "menu.json").read_text())
        items = {item["name"]: item["action"] for item in contents["items"][0]["items"]}
        dashboard = [a for n, a in items.items() if "dashboard" in a]
        image = [a for n, a in items.items() if "--image" in a]
        self.assertTrue(dashboard, "menu must expose a dashboard entry with an explicit flag")
        self.assertTrue(image, "menu must expose the legacy image viewer entry")
        for name, action in items.items():
            if "dashboard" in action:
                self.assertIn("dashboard", name.lower(),
                              "dashboard action must be labelled as a dashboard")
                self.assertNotIn("image", name.lower())


if __name__ == "__main__":
    unittest.main()
