# -*- coding: utf-8 -*-
"""pytest 共享配置：导入路径引导、配置/环境隔离、mock 服务 fixture。

运行方式（仓库约定）：cd cli && python -m pytest tests -v
"""
import os
import sys

import pytest

TESTS_DIR = os.path.dirname(os.path.abspath(__file__))
CLI_DIR = os.path.dirname(TESTS_DIR)

# cli/ 目录无 __init__.py：手动把 cli 与 cli/tests 加入 sys.path，
# 使测试可以 `import skillhub` 与 `import mock_server`。
for _p in (CLI_DIR, TESTS_DIR):
    if _p not in sys.path:
        sys.path.insert(0, _p)

import skillhub        # noqa: E402
import mock_server     # noqa: E402


@pytest.fixture(autouse=True)
def isolated_config_and_env(monkeypatch, tmp_path):
    """每个测试的配置读写都重定向到 tmp_path，SKILLHUB_* 环境变量清空。

    保证测试绝不读写真实 ~/.skillhub/config.json。
    注意：只影响进程内调用；e2e 子进程由 test_e2e.py 的 run fixture
    通过 USERPROFILE/HOME 重定向实现同等隔离。
    """
    cfg_dir = tmp_path / "skillhub-config"
    monkeypatch.setattr(skillhub, "CONFIG_DIR", str(cfg_dir))
    monkeypatch.setattr(skillhub, "CONFIG_PATH", str(cfg_dir / "config.json"))
    for var in ("SKILLHUB_URL", "SKILLHUB_TOKEN", "SKILLHUB_SKILLS_DIR"):
        monkeypatch.delenv(var, raising=False)
    # 旁路系统代理，保证进程内/子进程的 127.0.0.1 请求直达 mock 服务
    monkeypatch.setenv("NO_PROXY", "*")
    monkeypatch.setenv("no_proxy", "*")


@pytest.fixture()
def tmp_home(monkeypatch, tmp_path):
    """把 ~ 重定向到临时目录（Windows 下 os.path.expanduser 读 USERPROFILE）。"""
    home = tmp_path / "home"
    home.mkdir()
    monkeypatch.setenv("USERPROFILE", str(home))
    monkeypatch.setenv("HOME", str(home))
    return home


@pytest.fixture()
def mock_hub():
    """本地假 skill-hub 服务（每个测试独立端口），测试体内可直接改属性编程响应。"""
    hub = mock_server.MockHub().start()
    yield hub
    hub.stop()
