import pytest

from kerncount import settings


def test_a_hand_edited_settings_file_with_a_windows_path_gets_a_readable_error(tmp_path):
    (tmp_path / "settings.toml").write_text('[project]\nraw_dir = "C:\\Users\\lab\\data"\n', encoding="utf-8")
    with pytest.raises(ValueError) as e:
        settings.load(tmp_path)
    msg = str(e.value)
    assert str(tmp_path / "settings.toml") in msg and "line 2" in msg
    assert "forward slashes" in msg  # the likely cause: backslashes in a quoted path


def test_a_valid_settings_file_still_loads(tmp_path):
    (tmp_path / "settings.toml").write_text('[project]\nraw_dir = "C:/Users/lab/data"\n', encoding="utf-8")
    assert settings.load(tmp_path)["project"]["raw_dir"] == "C:/Users/lab/data"
