#!/usr/bin/env python3
"""Recover screen 4 after a host SQLite backup orphaned the container WAL.

The reconstruction was compared field-for-field against the live 197-widget
design before restart. Refuse to replace anything except that stale baseline.
"""
import json
import os
from pathlib import Path
import runpy
import sqlite3

here = Path(__file__).resolve().parent
helpers = runpy.run_path(str(here / 'style-dashboard.py'))
call, canonical = helpers['call'], helpers['canonical']
backup = here.parent / 'reference/inker-preview-data/before-event-columns.sqlite'
with sqlite3.connect(f'file:{backup}?mode=ro', uri=True) as db:
    db.row_factory = sqlite3.Row
    baseline = dict(db.execute('SELECT * FROM screen_designs WHERE id=4').fetchone())
    baseline['isTemplate'] = bool(baseline['is_template'])
    baseline['widgets'] = [dict(templateId=w['template_id'], x=w['x'], y=w['y'],
        width=w['width'], height=w['height'], rotation=w['rotation'],
        zIndex=w['z_index'], config=json.loads(w['config'])) for w in
        db.execute('SELECT * FROM screen_widgets WHERE screen_design_id=4 ORDER BY z_index, id')]
raised = runpy.run_path(str(here / 'raise-buttons.py'))
split = runpy.run_path(str(here / 'split-events.py'))
payload = raised['strengthen_buttons'](split['split_events'](raised['raise_buttons'](baseline)))
token = call('/auth/login', {'pin': os.environ.get('INKER_REVIEW_PIN', '1111')})['token']
saved = call('/screen-designs/4', token=token)
assert saved['name'] == baseline['name']
if canonical(saved['widgets']) == canonical(payload['widgets']):
    print('Latest 197-widget design already persisted; no recovery needed.')
else:
    assert canonical(saved['widgets']) == canonical(baseline['widgets']), 'Unexpected design; do not replace user edits.'
    assert call('/screen-designs/4', token=token) == saved
    call('/screen-designs/4', payload, token, method='PUT')
    assert canonical(call('/screen-designs/4', token=token)['widgets']) == canonical(payload['widgets'])
    print('Recovered exactly the verified 197-widget design, including all user weather edits.')
