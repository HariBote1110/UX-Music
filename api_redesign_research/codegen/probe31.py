"""Mechanically copy the contract and convert nullable for the 3.1 probe."""
from pathlib import Path
import yaml
root = Path(__file__).parent
value = yaml.safe_load((root / 'openapi.yaml').read_text())
value['openapi'] = '3.1.0'
def convert(node):
    if isinstance(node, dict):
        if node.pop('nullable', False):
            node['type'] = [node['type'], 'null']
        for child in node.values():
            convert(child)
    elif isinstance(node, list):
        for child in node:
            convert(child)
convert(value)
(root / 'openapi-3.1.yaml').write_text(yaml.safe_dump(value, allow_unicode=True, sort_keys=False))
