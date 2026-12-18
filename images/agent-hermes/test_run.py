import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class ResumeTest(unittest.TestCase):
    def test_missing_session_retries_once_with_history(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            home = root / 'home'
            home.mkdir()
            (home / 'state.db').touch()
            task = root / 'task.json'
            history = root / 'history.txt'
            history.write_text('prior conversation and current turn')
            task.write_text('{"prompt":"current turn","session_id":"missing","history_prompt_file":"' + str(history) + '"}')
            runner = root / 'runner'
            runner.write_text('#!/bin/sh\nexit 0\n')
            runner.chmod(0o755)
            hermes = root / 'hermes'
            hermes.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$CALLS"\ncase "$*" in *--resume*) exit 3;; esac\n')
            hermes.chmod(0o755)
            script = Path(__file__).with_name('run.sh').read_text().replace('/opt/buddy/bin/buddy-runner', str(runner)).replace('/usr/local/bin/hermes', str(hermes))
            calls = root / 'calls'
            subprocess.run(['bash', '-c', script], check=True, env=dict(os.environ, BUDDY_TASK_FILE=str(task), HERMES_HOME=str(home), CALLS=str(calls)))
            lines = calls.read_text().splitlines()
            self.assertEqual(len(lines), 2)
            self.assertIn('--resume missing -q current turn', lines[0])
            self.assertIn('-q prior conversation and current turn', lines[1])
            self.assertNotIn('--resume', lines[1])


if __name__ == '__main__':
    unittest.main()
