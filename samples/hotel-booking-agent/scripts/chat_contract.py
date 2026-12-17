"""Checks the running agent's 422 answers against the HTTPValidationError limit in agent/openapi.yaml."""
import argparse
import json
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen

import yaml

SPEC = Path(__file__).resolve().parent.parent / 'agent' / 'openapi.yaml'

# Bodies that fail validation, the last with every ChatRequest field wrong.
BAD_BODIES = [
    {},
    [],
    'text',
    {'message': 'hi'},
    {'message': ['x'], 'session_id': None, 'context': 'x'},
]


def declared_limit():
    spec = yaml.safe_load(SPEC.read_text())
    return spec['components']['schemas']['HTTPValidationError']['properties']['detail']['maxItems']


def post(agent, body):
    request = Request(f'{agent}/chat', data=json.dumps(body).encode(), headers={'Content-Type': 'application/json'})
    try:
        with urlopen(request, timeout=10) as response:
            return response.status, json.load(response)
    except HTTPError as error:
        return error.code, json.load(error)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--agent', required=True)
    agent = parser.parse_args().agent.rstrip('/')

    limit = declared_limit()
    with urlopen(f'{agent}/openapi.json', timeout=10) as response:
        fields = json.load(response)['components']['schemas']['ChatRequest']['properties']
    if len(fields) > limit:
        raise SystemExit(f'ChatRequest has {len(fields)} fields but openapi.yaml allows {limit} validation errors')

    most = 0
    for body in BAD_BODIES:
        status, answer = post(agent, body)
        if status != 422:
            raise SystemExit(f'Expected 422 for {body!r}, got {status}: {answer}')
        count = len(answer['detail'])
        if count > limit:
            raise SystemExit(f'{body!r} produced {count} validation errors; openapi.yaml allows {limit}')
        most = max(most, count)
    if most != len(fields):
        raise SystemExit(f'Expected one error per ChatRequest field ({len(fields)}), at most {most} came back')
    print(f'validation errors stay within maxItems {limit} ({len(fields)} ChatRequest fields)')


if __name__ == '__main__':
    main()
