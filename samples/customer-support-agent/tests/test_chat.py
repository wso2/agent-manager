import unittest
from unittest.mock import Mock, patch

from fastapi.testclient import TestClient


class ChatTests(unittest.TestCase):
    def test_chat_accepts_only_text_fields(self):
        with patch.dict("sys.modules", {"agent.agent": Mock()}):
            import app

        with TestClient(app.app) as client, patch.object(app, "run_agent", return_value="ok") as run:
            payload = {"session_id": "demo", "message": "hello"}
            for field in payload:
                for value in ([["hello"]], {"text": "hello"}, 42, None):
                    with self.subTest(field=field, value=value):
                        response = client.post("/chat", json={**payload, field: value})
                        self.assertEqual(response.status_code, 422)
            run.assert_not_called()
            response = client.post("/chat", json=payload)
            self.assertEqual(response.json(), {"response": "ok"})
            run.assert_called_once_with("demo", "hello")
