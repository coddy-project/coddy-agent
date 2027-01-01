Feature: Reloading systemd user units on a Debian package upgrade
  Scenario: Upgrading Coddy reloads user units without restarting the service
    Given systemd is running and init-system-helpers supports user daemon-reload
    When the Debian postinst configures Coddy with a previous version
    Then the only service command is deb-systemd-invoke --user daemon-reload
