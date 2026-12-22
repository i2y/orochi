# Writes the tests of the regex crate that its string API runs (testdata/*.toml,
# filtered as in tests/suite_string.rs) as lines of JSON:
# [name, pattern, text, does it match or null for an error, options].
#
#   python3 suite.py <regex>/testdata > suite.jsonl
import json
import sys
import tomllib
from pathlib import Path

for path in sorted(Path(sys.argv[1]).glob('*.toml')):
    if path.stem == 'regex-lite':
        continue  # the tests of another crate, which knows only ASCII
    for test in tomllib.loads(path.read_text()).get('test', []):
        pattern = test['regex']
        text = test['haystack']
        if isinstance(pattern, list):
            if len(pattern) != 1:
                continue
            pattern = pattern[0]
        if test.get('unescape'):
            text = text.encode().decode('unicode_escape').encode('latin-1')
            try:
                text = text.decode()
            except UnicodeDecodeError:
                continue
        if (test.get('search-kind', 'leftmost') != 'leftmost' or test.get('match-kind', 'leftmost-first') != 'leftmost-first'
                or test.get('anchored') and test.get('match-limit') != 1 or 'bounds' in test
                or not test.get('utf8', True)):
            continue
        options = ''
        if test.get('case-insensitive'):
            options += 'i'
        if not test.get('unicode', True):
            options += '-u'
        if 'line-terminator' in test:
            continue  # an option that a pattern cannot set
        match = bool(test['matches']) if test.get('compiles', True) else None
        if test.get('anchored'):
            continue  # the string API searches everywhere
        print(json.dumps([path.stem + '/' + test['name'], pattern, text, match, options], ensure_ascii=True))
