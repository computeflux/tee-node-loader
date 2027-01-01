import { useNavigation } from "@/contexts/NavigationContext";
import Dashboard from "@/pages/Dashboard";
import NodeLogs from "@/pages/NodeLogs";
import Settings from "@/pages/Settings";
import type React from "react";

const PageRouter: React.FC = () => {
  const { currentPage } = useNavigation();

  switch (currentPage) {
    case "dashboard":
      return <Dashboard />;
    case "node-logs":
      return <NodeLogs />;
    case "settings":
      return <Settings />;
    default:
      return <Dashboard />;
  }
};

export default PageRouter;
