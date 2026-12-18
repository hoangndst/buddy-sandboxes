#!/usr/bin/env python3
"""Translate Hermes stream-json into the Buddy image event contract."""
import json
import os
import sys


def emit(event_type, **data):
    print(json.dumps(dict(buddy_event=1, type=event_type, data=data)), flush=True)


def text_value(value):
    if value is None:
        return ''
    if isinstance(value, str):
        return value
    return json.dumps(value, ensure_ascii=False)


def main():
    response = os.environ.get('BUDDY_RESPONSE_FILE', '/run/buddy/response.txt')
    chunks = []
    streamed_since_tool = False
    for line in sys.stdin:
        try:
            event = json.loads(line)
        except ValueError:
            if 'tirith' not in line.lower():
                emit('log', text=line.rstrip())
            continue
        if not isinstance(event, dict):
            continue
        kind = event.get('type')
        if kind == 'system':
            emit('status', phase='running', sessionId=event.get('session_id', ''))
        elif kind in ('tool_use', 'tool_result'):
            if kind == 'tool_use':
                chunks.clear()
                streamed_since_tool = False
            data = dict(id=event.get('tool_call_id') or event.get('name', 'unknown'), name=event.get('name', 'unknown'))
            if kind == 'tool_use':
                data.update(kind='command' if data['name'] == 'terminal' else 'tool', status='running', input=event.get('input', {}))
            else:
                output = text_value(event.get('output'))
                data.update(status='failed' if event.get('is_error') else 'completed', output=output, truncated=len(output) >= 5003 and output.endswith('...'))
            emit('tool_call', **data)
        elif kind == 'text':
            text = text_value(event.get('text'))
            chunks.append(text)
            streamed_since_tool = True
            emit('message', text=text, role='assistant')
        elif kind == 'result':
            text = text_value(event.get('text')) or ''.join(chunks)
            with open(response, 'w', encoding='utf-8') as out:
                out.write(text)
            if text and (not streamed_since_tool or ''.join(chunks) != text):
                emit('message', text=text, role='assistant')
                chunks[:] = [text]
                streamed_since_tool = True
            tokens = event.get('tokens', {})
            if tokens:
                emit('usage', inputTokens=tokens.get('input', 0), outputTokens=tokens.get('output', 0))
            emit('status', phase='failed' if event.get('exit_code') else 'completed', sessionId=event.get('session_id', ''))
            if event.get('error'):
                emit('error', message=event['error'])
    if chunks and not os.path.exists(response):
        with open(response, 'w', encoding='utf-8') as out:
            out.write(''.join(chunks))


if __name__ == '__main__':
    main()
