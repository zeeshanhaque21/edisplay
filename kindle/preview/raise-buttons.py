#!/usr/bin/env python3
"""Add hard grayscale shadows/bevels to the four existing button faces."""
import copy
import os
from pathlib import Path
import runpy
import sys

m = runpy.run_path(str(Path(__file__).with_name('style-dashboard.py')))
call, canonical, FIELDS = m['call'], m['canonical'], m['FIELDS']


def raise_buttons(saved):
    result = {k: copy.deepcopy(saved[k]) for k in ('name', 'description', 'width', 'height', 'background', 'isTemplate')}
    widgets = [{k: copy.deepcopy(w[k]) for k in FIELDS if k in w} for w in saved['widgets']]
    result['widgets'] = widgets
    labels = ('Start focus', 'Name / recent', '25 / 5 min', '+ Event')
    for name in labels:
        matches = [w for w in widgets if w['config'].get('text') == name]
        assert len(matches) == 1, f'Expected one button label: {name}'
        label = matches[0]
        faces = [w for w in widgets if w['x'] == label['x'] - 22 and
                 w['y'] == label['y'] - 18 and w['width'] == label['width'] + 44 and
                 w['height'] == 86 and w['config'].get('borderWidth') == 2]
        assert len(faces) == 1, f'Expected existing button face: {name}'
        face = faces[0]
        x, y, width, height = (face[k] for k in ('x', 'y', 'width', 'height'))
        assert not any(w['x'] == x + width and w['y'] == y + 6 and
                       w['width'] == 6 and w['config'].get('backgroundColor') == '#888888'
                       for w in widgets), 'Buttons already raised; refusing to duplicate shadows.'
        # Hard edges survive quantization; no blur, gradient, image or dependency.
        for px, py, pw, ph, color, layer in (
            (x + width, y + 6, 6, height, '#888888', 0),
            (x + 6, y + height, width, 6, '#888888', 0),
            (x + width - 5, y + 4, 3, height - 6, '#DDDDDD', 1),
            (x + 4, y + height - 5, width - 6, 3, '#DDDDDD', 1),
        ):
            widgets.append(dict(templateId=face['templateId'], x=px, y=py,
                width=pw, height=ph, zIndex=layer, rotation=0,
                config=dict(backgroundColor=color, borderWidth=0)))
    assert widgets[:len(saved['widgets'])] == [
        {k: w[k] for k in FIELDS if k in w} for w in saved['widgets']]
    assert all(w['x'] + w['width'] <= 2480 and w['y'] + w['height'] <= 1860 for w in widgets)
    return result


def strengthen_buttons(saved):
    """Retain existing decorations, increase depth and add top/left highlights."""
    result = copy.deepcopy(saved)
    widgets = result['widgets']
    faces = [w for w in widgets if w['height'] == 86 and w['config'].get('borderWidth') == 2]
    assert len(faces) == 4
    for face in faces:
        x, y, width, height = (face[k] for k in ('x', 'y', 'width', 'height'))
        def ornament(px, py, color):
            found = [w for w in widgets if w['x'] == px and w['y'] == py and
                     w['config'].get('backgroundColor') == color]
            assert len(found) == 1, 'Expected original button effect; refusing to overwrite edits.'
            return found[0]
        shadow_right = ornament(x + width, y + 6, '#888888')
        shadow_right.update(y=y + 10, width=10)
        shadow_right['config']['backgroundColor'] = '#666666'
        shadow_bottom = ornament(x + 6, y + height, '#888888')
        shadow_bottom.update(x=x + 10, height=10)
        shadow_bottom['config']['backgroundColor'] = '#666666'
        right = ornament(x + width - 5, y + 4, '#DDDDDD')
        right.update(x=x + width - 6, width=4)
        right['config']['backgroundColor'] = '#BBBBBB'
        bottom = ornament(x + 4, y + height - 5, '#DDDDDD')
        bottom.update(y=y + height - 6, height=4)
        bottom['config']['backgroundColor'] = '#BBBBBB'
        face['config']['backgroundColor'] = '#EEEEEE'
        for px, py, pw, ph in ((x + 2, y + 2, width - 4, 4), (x + 2, y + 2, 4, height - 4)):
            widgets.append(dict(templateId=face['templateId'], x=px, y=py,
                width=pw, height=ph, zIndex=1, rotation=0,
                config=dict(backgroundColor='#FFFFFF', borderWidth=0)))
    return result


if __name__ == '__main__':
    token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
    saved = call('/screen-designs/4', token=token)
    payload = raise_buttons(saved)
    print('Checked four raised buttons; all existing widgets, including resized weather, are unchanged.')
    if '--apply' in sys.argv:
        assert call('/screen-designs/4', token=token) == saved, 'Design changed during preparation.'
        call('/screen-designs/4', payload, token, method='PUT')
        assert canonical(call('/screen-designs/4', token=token)['widgets']) == canonical(payload['widgets'])
        print('Saved 6-pixel offset shadows and 3-pixel bevels on the four button faces.')
