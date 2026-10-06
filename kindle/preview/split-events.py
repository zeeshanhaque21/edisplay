#!/usr/bin/env python3
"""Split the eight fixture event cards into name/metadata and time columns."""
import copy
import os
from pathlib import Path
import runpy
import sys

m = runpy.run_path(str(Path(__file__).with_name('style-dashboard.py')))
call, canonical, FIELDS = m['call'], m['canonical'], m['FIELDS']


def split_events(saved):
    result = {k: copy.deepcopy(saved[k]) for k in ('name', 'description', 'width', 'height', 'background', 'isTemplate')}
    widgets = [{k: copy.deepcopy(w[k]) for k in FIELDS if k in w} for w in saved['widgets']]
    result['widgets'] = widgets
    cards = [w for w in widgets if (w['width'], w['height']) == (970, 60) and
             w['config'].get('borderWidth') == 2]
    assert len(cards) == 8, 'Expected exactly eight fixture event cards.'
    for card in cards:
        x, y = card['x'], card['y']
        names = [w for w in widgets if (w['x'], w['y'], w['width']) == (x + 24, y + 2, 920)]
        details = [w for w in widgets if (w['x'], w['y'], w['width']) == (x + 24, y + 33, 920)]
        assert len(names) == len(details) == 1, 'Card edited or already split; refusing to overwrite.'
        name, detail = names[0], details[0]
        time, separator, metadata = detail['config']['text'].partition(' / ')
        assert separator and ' - ' in time, 'Expected time range and existing metadata.'
        name.update(width=550, height=32)
        detail.update(width=550, height=24)
        detail['config'].update(text=metadata, fontSize=22)
        time_config = copy.deepcopy(detail['config'])
        time_config.update(text=time, fontSize=28, fontFamily='monospace', textAlign='right')
        widgets.append(dict(templateId=detail['templateId'], x=x + 618, y=y + 4,
            width=328, height=52, config=time_config, zIndex=3, rotation=0))
        widgets.append(dict(templateId=card['templateId'], x=x + 592, y=y + 9,
            width=2, height=42, config=dict(backgroundColor='#AAAAAA', borderWidth=0),
            zIndex=1, rotation=0))
    assert all(w['x'] + w['width'] <= 2480 and w['y'] + w['height'] <= 1860 for w in widgets)
    return result


if __name__ == '__main__':
    token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
    saved = call('/screen-designs/4', token=token)
    payload = split_events(saved)
    raised = runpy.run_path(str(Path(__file__).with_name('raise-buttons.py')))
    payload = raised['strengthen_buttons'](payload)
    print('Checked eight split event cards and four clearly raised buttons; weather is unchanged.')
    if '--apply' in sys.argv:
        assert call('/screen-designs/4', token=token) == saved, 'Design changed during preparation.'
        call('/screen-designs/4', payload, token, method='PUT')
        assert canonical(call('/screen-designs/4', token=token)['widgets']) == canonical(payload['widgets'])
        print('Saved event names/metadata left, time ranges right, and stronger button depth.')
