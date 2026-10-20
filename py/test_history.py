import unittest
from types import SimpleNamespace
from abstraction.facade.client import LogHistory, LogObserver
import abstraction.logging as rec


class HistoryControls(unittest.TestCase):
    def test_refusal_progress_and_bounds(self):
        record = rec.Record(schema=1, time="2026-09-13T00:00:00Z", level=1, msg="test", attrs={})
        reader = LogHistory(None)
        def response(page):
            reader._client = SimpleNamespace(read=lambda *args: page)
        good = rec.Page(outcome="page", records=[record], next="next", at_end=True)
        response(good)
        self.assertIs(reader.read("cursor", 1, 65536), good)
        for page in (
            rec.Page(outcome="page", records=[record], next="cursor", at_end=True),
            rec.Page(outcome="page", records=[], next="next", at_end=False),
            rec.Page(outcome="gap", records=[record], next="cursor", at_end=False),
            rec.Page(outcome="gap", records=[], next="changed", at_end=False),
            rec.Page(outcome="page", records=[record, record], next="next", at_end=True),
        ):
            response(page)
            with self.assertRaises(ValueError):
                reader.read("cursor", 1, 65536)
        response(good)
        with self.assertRaises(ValueError):
            reader.read("cursor", 1, 1)
        with self.assertRaises(ValueError):
            reader.read("cursor", True, 65536)

    def test_usage_passes_the_provider_result_through(self):
        reader = LogHistory(None)
        available = rec.HistoryUsageResult(outcome=rec.HistoryUsageOutcome.AVAILABLE,
                                           usage=rec.HistoryUsage(retained_bytes=42, oldest="2026-09-13T00:00:00Z", max_use=1024))
        unavailable = rec.HistoryUsageResult(outcome=rec.HistoryUsageOutcome.UNAVAILABLE)
        for result in (available, unavailable):
            reader._client = SimpleNamespace(usage=lambda: result)
            self.assertIs(reader.usage(), result)
        self.assertEqual(available.usage.retained_bytes, 42)
        self.assertIsNone(unavailable.usage)

    def test_observer_checks_pages_with_the_reader_bounds(self):
        record = rec.Record(schema=1, time="2026-09-13T00:00:00Z", level=1, msg="test", attrs={})
        observer = LogObserver(SimpleNamespace(deadline=1.0))
        def response(page):
            observer._codec = SimpleNamespace(encode=rec.encode,
                                              HistoryObserverClient=lambda transport: SimpleNamespace(observe=lambda *args: page))
        good = rec.Page(outcome="page", records=[record], next="next", at_end=True)
        response(good)
        self.assertIs(observer.observe("cursor", 1, 65536, 0), good)
        unsupported = rec.Page(outcome="unsupported", records=[], next="cursor", at_end=False)
        response(unsupported)
        self.assertIs(observer.observe("cursor", 1, 65536, 0), unsupported)
        response(rec.Page(outcome="page", records=[record, record], next="next", at_end=True))
        with self.assertRaises(ValueError):
            observer.observe("cursor", 1, 65536, 0)

    def test_observer_refuses_read_and_usage(self):
        observer = LogObserver(None)
        with self.assertRaisesRegex(TypeError, "LogHistory"):
            observer.read("cursor", 1, 65536)
        with self.assertRaisesRegex(TypeError, "LogHistory"):
            observer.usage()


if __name__ == "__main__":
    unittest.main()
