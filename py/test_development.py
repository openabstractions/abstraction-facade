"""FAC-B5: the development runtime pairs its endpoint with its program."""
import os
import sys
import unittest
from unittest import mock

from abstraction.facade.client import RUNTIME_ENDPOINT_VARIABLE, select_development
from abstraction.ipc import Library, ServerExpectation, FrameError, PROOF_UNAVAILABLE


class SelectDevelopment(unittest.TestCase):
    def test_rule(self):
        program = os.path.abspath(sys.executable)
        with mock.patch.dict(os.environ, {RUNTIME_ENDPOINT_VARIABLE: ""}):
            with self.assertRaises(ValueError):
                select_development(program)
            with self.assertRaises(ValueError):
                select_development("relative", "explicit")
        expected = ServerExpectation(2, 'fixture-account', os.path.normpath(program))
        with mock.patch.dict(os.environ, {RUNTIME_ENDPOINT_VARIABLE: "from-environment"}), \
             mock.patch.object(ServerExpectation, 'current_account', return_value=expected) as query:
            endpoint, server = select_development(program)
            self.assertEqual(endpoint, "from-environment")
            self.assertEqual(server.program, os.path.normpath(program))
            self.assertIn(server.principal_kind, (1, 2))
            self.assertEqual(select_development(program, "explicit")[0], "explicit")
            query.assert_called_with(program, library=None)

    def test_invalid_selection_precedes_loading_and_supplied_library_errors_propagate(self):
        with mock.patch.dict(os.environ, {RUNTIME_ENDPOINT_VARIABLE: ''}), \
             mock.patch('abstraction.ipc.Library', side_effect=AssertionError('native load')):
            for program, endpoint in ((os.path.abspath('runtime'), ''), ('relative', 'explicit')):
                with self.subTest(program=program), self.assertRaises(ValueError):
                    select_development(program, endpoint)
        library = mock.Mock()
        library.current_principal.return_value = (2, 'fixture-account')
        program = os.path.abspath('runtime')
        endpoint, server = select_development(program, 'explicit', library=library)
        self.assertEqual((endpoint, server), ('explicit', ServerExpectation(2, 'fixture-account', program)))
        library.current_principal.side_effect = FrameError(PROOF_UNAVAILABLE, 'old native library')
        with mock.patch('subprocess.Popen', side_effect=AssertionError('account process')), \
             self.assertRaises(FrameError) as caught:
            select_development(program, 'explicit', library=library)
        self.assertEqual(caught.exception.status, PROOF_UNAVAILABLE)


@unittest.skipUnless(os.environ.get('ABSTRACTION_IPC_LIBRARY'), 'explicit compiled shared client required')
class CompiledDevelopment(unittest.TestCase):
    def test_default_client_pairs_native_principal_without_registration_or_runtime(self):
        from abstraction.ipc import _native
        with mock.patch.object(_native, 'installed_library_path', side_effect=AssertionError('installed registration')), \
             mock.patch('subprocess.Popen', side_effect=AssertionError('selection child')), \
             mock.patch.object(Library, 'select_runtime', side_effect=AssertionError('installed runtime selection')), \
             mock.patch.object(Library, 'activate_runtime', side_effect=AssertionError('runtime activation')):
            endpoint, expected = select_development(sys.executable, 'explicit-fixture-endpoint')
        self.assertEqual(endpoint, 'explicit-fixture-endpoint')
        self.assertEqual(expected.program, os.path.normpath(sys.executable))
        self.assertEqual(expected.principal_kind, 1 if sys.platform == 'win32' else 2)
        self.assertTrue(expected.principal)


if __name__ == "__main__":
    unittest.main()
