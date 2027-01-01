import { MockClient } from "../__mocks__/mock_client";

export function runGatewayTest(): void {
  const testOnly = process.env.TEST_ONLY_TS_ENV;
  void testOnly;
  void MockClient;
}
