import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class StreamAdapterTest(unittest.TestCase):
    def test_null_tool_output_and_text_are_safe(self):
        events = [
            {'type': 'tool_result', 'name': 'terminal', 'tool_call_id': 't1', 'output': None},
            {'type': 'text', 'text': None},
            {'type': 'result', 'text': None},
        ]
        with tempfile.TemporaryDirectory() as directory:
            response = Path(directory) / 'response.txt'
            result = subprocess.run(
                ['python3', str(Path(__file__).with_name('stream_adapter.py'))],
                input='\n'.join(json.dumps(event) for event in events), text=True,
                capture_output=True, check=True,
                env=dict(os.environ, BUDDY_RESPONSE_FILE=str(response)),
            )
            output = [json.loads(line) for line in result.stdout.splitlines()]
            self.assertEqual(output[0]['data']['output'], '')
            self.assertEqual(output[1]['data']['text'], '')
            self.assertEqual(response.read_text(), '')

    def test_structured_tool_output_and_final_text_are_serialized(self):
        events = [
            {'type': 'tool_result', 'name': 'terminal', 'tool_call_id': 't1', 'output': {'ok': True}},
            {'type': 'text', 'text': {'draft': 'partial'}},
            {'type': 'result', 'text': {'answer': 'final'}},
        ]
        with tempfile.TemporaryDirectory() as directory:
            response = Path(directory) / 'response.txt'
            result = subprocess.run(
                ['python3', str(Path(__file__).with_name('stream_adapter.py'))],
                input='\n'.join(json.dumps(event) for event in events), text=True,
                capture_output=True, check=True,
                env=dict(os.environ, BUDDY_RESPONSE_FILE=str(response)),
            )
            output = [json.loads(line) for line in result.stdout.splitlines()]
            self.assertEqual(output[0]['data']['output'], '{"ok": true}')
            self.assertEqual(output[1]['data']['text'], '{"draft": "partial"}')
            self.assertEqual(response.read_text(), '{"answer": "final"}')
            self.assertEqual(output[2]['data']['text'], '{"answer": "final"}')

    def test_result_is_emitted_after_tool_even_when_commentary_was_streamed(self):
        events = [
            {'type': 'text', 'text': 'partial'},
            {'type': 'tool_use', 'name': 'terminal', 'tool_call_id': 't1'},
            {'type': 'tool_result', 'name': 'terminal', 'tool_call_id': 't1'},
            {'type': 'result', 'text': 'final'},
        ]
        with tempfile.TemporaryDirectory() as directory:
            response = Path(directory) / 'response.txt'
            result = subprocess.run(
                ['python3', str(Path(__file__).with_name('stream_adapter.py'))],
                input='\n'.join(json.dumps(event) for event in events), text=True,
                capture_output=True, check=True,
                env=dict(os.environ, BUDDY_RESPONSE_FILE=str(response)),
            )
            messages = [json.loads(line)['data']['text'] for line in result.stdout.splitlines()
                        if json.loads(line)['type'] == 'message']
            self.assertEqual(messages, ['partial', 'final'])
            self.assertEqual(response.read_text(), 'final')

    def test_stream_preserves_final_response_and_session(self):
        events = [
            {'type': 'system', 'session_id': 's1'},
            {'type': 'text', 'text': 'partial'},
            {'type': 'tool_use', 'name': 'terminal', 'tool_call_id': 't1', 'input': {'command': 'pwd'}},
            {'type': 'tool_result', 'name': 'terminal', 'tool_call_id': 't1', 'output': '/workspace'},
            {'type': 'result', 'text': 'final', 'session_id': 's1', 'tokens': {'input': 2, 'output': 3}},
        ]
        with tempfile.TemporaryDirectory() as directory:
            response = Path(directory) / 'response.txt'
            result = subprocess.run(
                ['python3', str(Path(__file__).with_name('stream_adapter.py'))],
                input='\n'.join(json.dumps(event) for event in events), text=True,
                capture_output=True, check=True,
                env=dict(os.environ, BUDDY_RESPONSE_FILE=str(response)),
            )
            output = [json.loads(line) for line in result.stdout.splitlines()]
            self.assertEqual(response.read_text(), 'final')
            self.assertEqual(output[0]['data']['sessionId'], 's1')
            self.assertEqual(output[-1]['data']['phase'], 'completed')
            self.assertEqual(output[-2]['data']['outputTokens'], 3)
            self.assertEqual(output[3]['data']['id'], 't1')


if __name__ == '__main__':
    unittest.main()
