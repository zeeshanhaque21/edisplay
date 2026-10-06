import json
from pathlib import Path
import unittest
import xml.etree.ElementTree as ET


APP = Path(__file__).resolve().parents[1] / "edisplay-kindle"


class PackageTest(unittest.TestCase):
    def test_kual_menu(self):
        config = ET.parse(APP / "config.xml").getroot()
        menu = config.find("./menus/menu")
        self.assertIsNotNone(menu, "KUAL requires <menus><menu type='json'>")
        self.assertEqual(menu.attrib["type"], "json")
        contents = json.loads((APP / menu.text).read_text())
        for item in contents["items"]:
            action = item["action"].split()
            self.assertTrue(action)
            self.assertTrue((APP / action[-1]).is_file())


if __name__ == "__main__":
    unittest.main()
