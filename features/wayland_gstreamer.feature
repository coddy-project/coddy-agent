Feature: Wayland GStreamer transport
  Scenario: Obtain fresh frames after idle time on one stream
    Given a Wayland video stream already sending raw frames
    When two actions request a frame each
    Then both frames are complete, distinct and still readable after shutdown
